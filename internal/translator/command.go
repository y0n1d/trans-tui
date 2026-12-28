package translator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	// defaultCommandTimeout is the per-request timeout used when CommandConfig.TimeoutSec <= 0.
	defaultCommandTimeout = 30 * time.Second

	// defaultCommandStopGrace is the grace period between SIGTERM and SIGKILL
	// when terminating a timed-out or canceled translation command process group.
	defaultCommandStopGrace = 200 * time.Millisecond

	// maxCommandStderrBytes caps captured child stderr so noisy command backends
	// cannot exhaust memory or flood error output.
	maxCommandStderrBytes = 4096
)

// CommandConfig holds configuration for the local command translation provider.
type CommandConfig struct {
	Command    []string // Executable and arguments launched directly via os/exec (no shell)
	Model      string   // Optional display model name (defaults to filepath.Base(Command[0]))
	TimeoutSec int      // Per-request timeout in seconds (default: 30 if <= 0)
}

// CommandProvider implements Translator by executing a local command directly
// via os/exec, writing source text to stdin and reading translated text from stdout.
type CommandProvider struct {
	config    CommandConfig
	timeout   time.Duration
	stopGrace time.Duration
}

// NewCommandProvider creates a CommandProvider with a defensive copy of cfg.Command.
func NewCommandProvider(cfg CommandConfig) *CommandProvider {
	return newCommandProviderWithOptions(cfg, 0, defaultCommandStopGrace)
}

func newCommandProviderWithOptions(cfg CommandConfig, timeoutOverride, stopGrace time.Duration) *CommandProvider {
	var cmdCopy []string
	if len(cfg.Command) > 0 {
		cmdCopy = make([]string, len(cfg.Command))
		copy(cmdCopy, cfg.Command)
	}
	cfg.Command = cmdCopy

	timeout := timeoutOverride
	if timeout <= 0 {
		if cfg.TimeoutSec > 0 {
			timeout = time.Duration(cfg.TimeoutSec) * time.Second
		} else {
			timeout = defaultCommandTimeout
		}
	}
	if stopGrace <= 0 {
		stopGrace = defaultCommandStopGrace
	}

	return &CommandProvider{
		config:    cfg,
		timeout:   timeout,
		stopGrace: stopGrace,
	}
}

// Translate executes the configured command in its own process group, writing
// req.Text to stdin (followed by immediate EOF) and reading the bounded
// translation from stdout.
func (p *CommandProvider) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	if p == nil || len(p.config.Command) == 0 || strings.TrimSpace(p.config.Command[0]) == "" {
		return TranslationResult{}, errors.New("command translator: command must not be empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return TranslationResult{}, ctx.Err()
	}

	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return TranslationResult{}, fmt.Errorf("command translator: create stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return TranslationResult{}, fmt.Errorf("command translator: create stdout pipe: %w", err)
	}

	hadInstruction := strings.TrimSpace(req.Instruction) != ""
	hadTargetOverride := req.DefaultTargetLang != "" && req.DefaultTargetLang != req.TargetLang
	targetLang := req.TargetLang
	if hadTargetOverride {
		targetLang = req.DefaultTargetLang
	}

	stderrBuf := newLimitedBuffer(maxCommandStderrBytes)
	cmd := exec.Command(p.config.Command[0], p.config.Command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = buildCommandEnv(os.Environ(), req.SourceLang, targetLang)
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return TranslationResult{}, fmt.Errorf("command translator: start command %q: %w", p.config.Command[0], err)
	}

	// Close child-owned pipe ends in the parent so early child exit yields
	// prompt EPIPE on stdin writes and EOF on stdout reads.
	_ = stdinR.Close()
	_ = stdoutW.Close()

	pgid := cmd.Process.Pid

	var closeStdinWOnce sync.Once
	closeStdinW := func() {
		closeStdinWOnce.Do(func() {
			_ = stdinW.Close()
		})
	}
	var closeStdoutROnce sync.Once
	closeStdoutR := func() {
		closeStdoutROnce.Do(func() {
			_ = stdoutR.Close()
		})
	}

	stdinDone := make(chan struct{})
	go func() {
		defer close(stdinDone)
		defer closeStdinW()
		if len(req.Text) > 0 {
			_, _ = io.WriteString(stdinW, req.Text)
		}
	}()

	var (
		stdoutData []byte
		stdoutErr  error
	)
	stdoutDone := make(chan struct{})
	go func() {
		defer close(stdoutDone)
		defer closeStdoutR()
		stdoutData, stdoutErr = readBody(stdoutR)
	}()

	var waitErr error
	waitDone := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(waitDone)
	}()

	terminated := false
	select {
	case <-waitDone:
	case <-runCtx.Done():
		terminated = true
		terminateProcessGroup(pgid, waitDone, p.stopGrace)
		closeStdoutR()
	}

	// Always unblock and join the stdin writer so no goroutine or fd leaks even
	// if the child exited early without reading stdin.
	closeStdinW()
	<-stdinDone

	// Wait for stdout draining to finish; if a detached descendant held stdout
	// open past runCtx, tear down the process group and close stdoutR.
	if terminated {
		<-stdoutDone
	} else {
		select {
		case <-stdoutDone:
		case <-runCtx.Done():
			terminated = true
			terminateProcessGroup(pgid, stdoutDone, p.stopGrace)
			closeStdoutR()
			<-stdoutDone
		}
	}

	// Wait for cmd.Wait() reaper if not already joined (always closed here).
	<-waitDone

	if ctx.Err() != nil {
		return TranslationResult{}, ctx.Err()
	}
	if terminated || runCtx.Err() != nil {
		return TranslationResult{}, fmt.Errorf("command %q timed out after %s: %w", p.config.Command[0], p.timeout, context.DeadlineExceeded)
	}
	if stdoutErr != nil {
		return TranslationResult{}, fmt.Errorf("command %q failed to read output: %w", p.config.Command[0], stdoutErr)
	}
	if waitErr != nil {
		stderrSnippet := strings.TrimSpace(stderrBuf.String())
		if stderrSnippet != "" {
			return TranslationResult{}, fmt.Errorf("command %q failed (%w): %s", p.config.Command[0], waitErr, stderrSnippet)
		}
		return TranslationResult{}, fmt.Errorf("command %q failed: %w", p.config.Command[0], waitErr)
	}

	translated := strings.TrimSpace(string(stdoutData))
	if translated == "" {
		stderrSnippet := strings.TrimSpace(stderrBuf.String())
		if stderrSnippet != "" {
			return TranslationResult{}, fmt.Errorf("command %q returned empty translation: %s", p.config.Command[0], stderrSnippet)
		}
		return TranslationResult{}, fmt.Errorf("command %q returned empty translation", p.config.Command[0])
	}

	model := strings.TrimSpace(p.config.Model)
	if model == "" {
		model = filepath.Base(p.config.Command[0])
	}

	res := TranslationResult{
		Translation: translated,
		Provider:    "command",
		Model:       model,
		TargetLang:  targetLang,
	}
	if hadInstruction || hadTargetOverride {
		res.DirectiveIgnored = true
		res.DirectiveNotice = "offline provider: directive ignored"
	}
	return res, nil
}

// buildCommandEnv copies base while removing any pre-existing TRANS_SOURCE_LANG
// or TRANS_TARGET_LANG entries, then appends the request's values.
func buildCommandEnv(base []string, sourceLang, targetLang string) []string {
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "TRANS_SOURCE_LANG=") || strings.HasPrefix(kv, "TRANS_TARGET_LANG=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TRANS_SOURCE_LANG="+sourceLang, "TRANS_TARGET_LANG="+targetLang)
	return env
}

// terminateProcessGroup signals -pgid with SIGTERM, waits up to grace for done
// to close, escalates to SIGKILL on -pgid if still alive, and blocks until done
// closes so the child is cleanly reaped.
func terminateProcessGroup(pgid int, done <-chan struct{}, grace time.Duration) {
	if pgid <= 0 {
		<-done
		return
	}
	select {
	case <-done:
		return
	default:
	}

	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		// Continue to wait/escalate so the child is still reaped.
	}

	timer := time.NewTimer(grace)
	select {
	case <-done:
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		return
	case <-timer.C:
		select {
		case <-done:
			return
		default:
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}

	<-done
}

// limitedBuffer captures at most limit bytes while silently discarding excess
// writes so noisy child stderr never blocks on a full pipe or grows unbounded.
type limitedBuffer struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remaining := b.limit - len(b.buf)
	if remaining <= 0 {
		if len(p) > 0 {
			b.truncated = true
		}
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf = append(b.buf, p[:remaining]...)
		b.truncated = true
	} else {
		b.buf = append(b.buf, p...)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.truncated {
		return string(b.buf)
	}
	return trimIncompleteUTF8(b.buf)
}

func trimIncompleteUTF8(data []byte) string {
	n := len(data)
	for i := 1; i <= utf8.UTFMax-1 && i <= n; i++ {
		if utf8.RuneStart(data[n-i]) {
			if !utf8.FullRune(data[n-i:]) {
				return string(data[:n-i])
			}
			break
		}
	}
	return string(data)
}
