package tts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	// defaultStopTimeout is the grace period between SIGTERM and SIGKILL when
	// tearing down a running TTS process group.
	defaultStopTimeout = 200 * time.Millisecond

	// maxStderrBytes caps captured child stderr so noisy audio/TTS backends
	// cannot grow memory unboundedly or corrupt the terminal.
	maxStderrBytes = 4096
)

// CommandSpeaker executes an external local TTS command, delivering text via
// stdin and enforcing exclusive, interruptible playback on a dedicated process
// group.
type CommandSpeaker struct {
	command     []string
	stopTimeout time.Duration

	// opMu serializes Stop() and the stop-previous + start-new prologue of
	// Speak() so two child processes are never alive concurrently.
	opMu sync.Mutex

	// activeMu guards active. It is held only for short pointer updates and
	// never while waiting on child I/O or process exit.
	activeMu sync.Mutex
	active   *activeRun
}

// NewCommandSpeaker returns a CommandSpeaker that launches command directly
// via os/exec without a shell wrapper. It defensively copies command and
// defaults the graceful SIGTERM-to-SIGKILL timeout to 200ms.
func NewCommandSpeaker(command []string) *CommandSpeaker {
	return newCommandSpeakerWithTimeout(command, defaultStopTimeout)
}

func newCommandSpeakerWithTimeout(command []string, stopTimeout time.Duration) *CommandSpeaker {
	var copied []string
	if len(command) > 0 {
		copied = make([]string, len(command))
		copy(copied, command)
	}
	if stopTimeout <= 0 {
		stopTimeout = defaultStopTimeout
	}
	return &CommandSpeaker{
		command:     copied,
		stopTimeout: stopTimeout,
	}
}

// Speak runs the configured command with text written to its stdin (followed by
// immediate EOF). If another playback is already active, Speak synchronously
// stops and reaps the previous process group before launching the new process.
func (s *CommandSpeaker) Speak(ctx context.Context, text string) error {
	if err := s.validateCommand(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return context.Canceled
	}

	s.opMu.Lock()
	if ctx.Err() != nil {
		s.opMu.Unlock()
		return context.Canceled
	}

	// Synchronously stop and reap any active process group before starting a new one.
	s.stopLocked()

	if ctx.Err() != nil {
		s.opMu.Unlock()
		return context.Canceled
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		s.opMu.Unlock()
		return fmt.Errorf("tts: create stdin pipe: %w", err)
	}

	stderrBuf := newLimitedBuffer(maxStderrBytes)
	cmd := exec.Command(s.command[0], s.command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin = pr
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		s.opMu.Unlock()
		return fmt.Errorf("tts: start command %q: %w", s.command[0], err)
	}
	// Close the parent's copy of the read end so only the child holds it;
	// early child exit will promptly yield EPIPE on writes to pw.
	_ = pr.Close()

	run := &activeRun{
		pgid:     cmd.Process.Pid,
		waitDone: make(chan struct{}),
	}

	s.activeMu.Lock()
	s.active = run
	s.activeMu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		run.markExited(waitErr)
		s.clearActive(run)
	}()

	// Release opMu only after s.active is published and the reaper goroutine
	// has been started, so any concurrent Stop() or Speak() can terminate and
	// reap this run cleanly.
	s.opMu.Unlock()

	var closePWOnce sync.Once
	closePW := func() {
		closePWOnce.Do(func() {
			_ = pw.Close()
		})
	}
	stdinDone := make(chan struct{})
	go func() {
		defer close(stdinDone)
		defer closePW()
		if len(text) > 0 {
			_, _ = io.WriteString(pw, text)
		}
	}()

	select {
	case <-run.waitDone:
	case <-ctx.Done():
		run.terminate(s.stopTimeout)
	}

	// Unblock and join the stdin writer so no goroutine or fd can leak even if
	// the child exited early or failed to drain stdin.
	closePW()
	<-stdinDone

	waitErr, stopped := run.result()
	if stopped || ctx.Err() != nil {
		return context.Canceled
	}
	if waitErr != nil {
		stderrSnippet := strings.TrimSpace(stderrBuf.String())
		if stderrSnippet != "" {
			return fmt.Errorf("tts: command %q failed (%w): %s", s.command[0], waitErr, stderrSnippet)
		}
		return fmt.Errorf("tts: command %q failed: %w", s.command[0], waitErr)
	}
	return nil
}

// Stop terminates any currently active playback process group (SIGTERM with
// grace period, escalating to SIGKILL) and waits synchronously until the child
// process has been reaped. It is safe to call when idle, multiple times, or
// concurrently with Speak.
func (s *CommandSpeaker) Stop() error {
	if s == nil {
		return nil
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.stopLocked()
	return nil
}

func (s *CommandSpeaker) validateCommand() error {
	if s == nil || len(s.command) == 0 || strings.TrimSpace(s.command[0]) == "" {
		return errors.New("tts: command must not be empty")
	}
	return nil
}

func (s *CommandSpeaker) stopLocked() {
	s.activeMu.Lock()
	r := s.active
	s.active = nil
	s.activeMu.Unlock()

	if r != nil {
		r.terminate(s.stopTimeout)
	}
}

func (s *CommandSpeaker) clearActive(r *activeRun) {
	s.activeMu.Lock()
	if s.active == r {
		s.active = nil
	}
	s.activeMu.Unlock()
}

type activeRun struct {
	pgid int

	waitDone chan struct{}

	mu       sync.Mutex
	exited   bool
	waitErr  error
	stopped  bool
	stopping bool
}

func (r *activeRun) markExited(err error) {
	r.mu.Lock()
	r.waitErr = err
	r.exited = true
	r.mu.Unlock()
	close(r.waitDone)
}

func (r *activeRun) result() (waitErr error, stopped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.waitErr, r.stopped
}

func (r *activeRun) terminate(grace time.Duration) {
	r.mu.Lock()
	if r.exited {
		r.mu.Unlock()
		<-r.waitDone
		return
	}
	r.stopped = true
	alreadyStopping := r.stopping
	r.stopping = true
	r.mu.Unlock()

	if !alreadyStopping && r.pgid > 0 {
		select {
		case <-r.waitDone:
			return
		default:
		}

		// Signal the entire process group; ignore ESRCH if already exited.
		if err := syscall.Kill(-r.pgid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			// Fall through to wait/escalate so the child is still reaped.
		}

		timer := time.NewTimer(grace)
		select {
		case <-r.waitDone:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		case <-timer.C:
			select {
			case <-r.waitDone:
				return
			default:
				_ = syscall.Kill(-r.pgid, syscall.SIGKILL)
			}
		}
	}

	<-r.waitDone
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
