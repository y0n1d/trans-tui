package translator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// TestCommandHelperProcess is invoked as a subprocess by CommandProvider tests
// when GO_WANT_COMMAND_HELPER_PROCESS=1 is set. It avoids relying on shell
// wrappers or external system utilities.
func TestCommandHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_COMMAND_HELPER_PROCESS") != "1" {
		return
	}

	args := os.Args
	sep := -1
	for i, arg := range args {
		if arg == "--" {
			sep = i
			break
		}
	}
	if sep == -1 || sep+1 >= len(args) {
		os.Exit(2)
	}
	mode := args[sep+1]
	rest := args[sep+2:]

	switch mode {
	case "echo":
		in, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(os.Stdout, "  [%s->%s] %s  \n",
			os.Getenv("TRANS_SOURCE_LANG"),
			os.Getenv("TRANS_TARGET_LANG"),
			string(in))
		os.Exit(0)

	case "env-check":
		// Emit inherited env var + exact count of TRANS_SOURCE_LANG / TRANS_TARGET_LANG entries.
		srcCount, tgtCount := 0, 0
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "TRANS_SOURCE_LANG=") {
				srcCount++
			}
			if strings.HasPrefix(kv, "TRANS_TARGET_LANG=") {
				tgtCount++
			}
		}
		fmt.Fprintf(os.Stdout, "inherit=%s src=%s(%d) tgt=%s(%d)\n",
			os.Getenv("TEST_COMMAND_INHERIT"),
			os.Getenv("TRANS_SOURCE_LANG"), srcCount,
			os.Getenv("TRANS_TARGET_LANG"), tgtCount)
		os.Exit(0)

	case "argv":
		fmt.Fprintln(os.Stdout, strings.Join(rest, "|"))
		os.Exit(0)

	case "empty":
		fmt.Fprint(os.Stdout, "   \n\t  ")
		os.Exit(0)

	case "empty-with-stderr":
		fmt.Fprint(os.Stderr, "  nothing translated  \n")
		os.Exit(0)

	case "fail":
		fmt.Fprint(os.Stderr, "  backend crashed: missing model  \n")
		os.Exit(3)

	case "big-stderr-fail":
		// Emit > 4096 bytes of 3-byte UTF-8 runes so truncation lands mid-rune.
		chunk := strings.Repeat("错", 2000) // 6000 bytes
		fmt.Fprint(os.Stderr, chunk)
		os.Exit(4)

	case "big-stdout":
		// Emit > 1 MiB to stdout.
		buf := bytes.Repeat([]byte("a"), maxResponseBody+4096)
		_, _ = os.Stdout.Write(buf)
		os.Exit(0)

	case "early-exit":
		// Exit immediately without reading stdin.
		fmt.Fprintln(os.Stdout, "fast-result")
		os.Exit(0)

	case "spawn-grandchild":
		// Spawn a grandchild in the same process group, write grandchild PID to
		// rest[0], then sleep until signaled.
		pidFile := rest[0]
		child := exec.Command(os.Args[0], "-test.run=TestCommandHelperProcess", "--", "sleep-forever")
		child.Env = os.Environ()
		if err := child.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "spawn grandchild: %v\n", err)
			os.Exit(10)
		}
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "write pidfile: %v\n", err)
			os.Exit(11)
		}
		_ = child.Wait()
		os.Exit(0)

	case "ignore-sigterm":
		// Ignore SIGTERM to verify SIGKILL escalation after the grace period.
		signal.Ignore(syscall.SIGTERM)
		if len(rest) > 0 {
			_ = os.WriteFile(rest[0], []byte("ready"), 0o600)
		}
		select {}

	case "sleep-forever":
		select {}

	default:
		fmt.Fprintf(os.Stderr, "unknown mode: %s\n", mode)
		os.Exit(2)
	}
}

func helperCommand(mode string, extra ...string) []string {
	cmd := []string{os.Args[0], "-test.run=TestCommandHelperProcess", "--", mode}
	cmd = append(cmd, extra...)
	return cmd
}

func TestCommandProvider_Validation(t *testing.T) {
	cases := []struct {
		name     string
		provider *CommandProvider
	}{
		{name: "nil provider", provider: nil},
		{name: "empty slice", provider: NewCommandProvider(CommandConfig{})},
		{name: "blank executable", provider: NewCommandProvider(CommandConfig{Command: []string{"   ", "--arg"}})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.provider.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
			if err == nil {
				t.Fatal("expected error for invalid command")
			}
		})
	}
}

func TestCommandProvider_SuccessAndModelFallback(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	origCmd := helperCommand("echo")
	p := NewCommandProvider(CommandConfig{Command: origCmd})
	// Mutating caller slice must not affect provider.
	origCmd[0] = "/nonexistent/mutated"

	res, err := p.Translate(context.Background(), TranslationRequest{
		Text:       "hello world",
		SourceLang: "en",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.Translation != "[en->zh] hello world" {
		t.Errorf("Translation = %q, want %q", res.Translation, "[en->zh] hello world")
	}
	if res.Provider != "command" {
		t.Errorf("Provider = %q, want %q", res.Provider, "command")
	}
	wantModel := filepath.Base(os.Args[0])
	if res.Model != wantModel {
		t.Errorf("Model = %q, want %q", res.Model, wantModel)
	}

	// Explicit Model overrides filepath.Base(Command[0]).
	pCustom := NewCommandProvider(CommandConfig{
		Command: helperCommand("echo"),
		Model:   "argos-en-zh",
	})
	res2, err := pCustom.Translate(context.Background(), TranslationRequest{
		Text:       "hi",
		SourceLang: "en",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("Translate (custom model): %v", err)
	}
	if res2.Model != "argos-en-zh" {
		t.Errorf("Model = %q, want %q", res2.Model, "argos-en-zh")
	}
}

func TestCommandProvider_NoShellInterpretation(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	rawArgs := []string{"; echo injected", "$(id)", "$HOME", "a && b", "quoted 'arg'"}
	p := NewCommandProvider(CommandConfig{
		Command: helperCommand("argv", rawArgs...),
	})
	res, err := p.Translate(context.Background(), TranslationRequest{Text: "x", TargetLang: "zh"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := strings.Join(rawArgs, "|")
	if res.Translation != want {
		t.Errorf("Translation = %q, want %q (shell metacharacters must stay literal)", res.Translation, want)
	}
}

func TestCommandProvider_EnvInheritanceAndDeduplication(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")
	t.Setenv("TEST_COMMAND_INHERIT", "kept-value")
	t.Setenv("TRANS_SOURCE_LANG", "stale-src")
	t.Setenv("TRANS_TARGET_LANG", "stale-tgt")

	p := NewCommandProvider(CommandConfig{Command: helperCommand("env-check")})
	res, err := p.Translate(context.Background(), TranslationRequest{
		Text:       "hello",
		SourceLang: "auto",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := "inherit=kept-value src=auto(1) tgt=zh(1)"
	if res.Translation != want {
		t.Errorf("Translation = %q, want %q", res.Translation, want)
	}

	// Direct unit test for duplicate entries in base slice.
	env := buildCommandEnv([]string{
		"FOO=bar",
		"TRANS_SOURCE_LANG=old1",
		"TRANS_SOURCE_LANG=old2",
		"TRANS_TARGET_LANG=old3",
		"TRANS_SOURCE_LANG_EXTRA=keep",
	}, "en", "fr")
	srcCount, tgtCount := 0, 0
	hasExtra := false
	for _, kv := range env {
		if kv == "TRANS_SOURCE_LANG=en" {
			srcCount++
		} else if strings.HasPrefix(kv, "TRANS_SOURCE_LANG=") {
			t.Errorf("unexpected stale entry: %s", kv)
		}
		if kv == "TRANS_TARGET_LANG=fr" {
			tgtCount++
		} else if strings.HasPrefix(kv, "TRANS_TARGET_LANG=") {
			t.Errorf("unexpected stale entry: %s", kv)
		}
		if kv == "TRANS_SOURCE_LANG_EXTRA=keep" {
			hasExtra = true
		}
	}
	if srcCount != 1 || tgtCount != 1 || !hasExtra {
		t.Errorf("unexpected env result: srcCount=%d tgtCount=%d hasExtra=%v env=%v", srcCount, tgtCount, hasExtra, env)
	}
}

func TestCommandProvider_EmptyOutputAndStderrOnFailure(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	t.Run("whitespace stdout returns error", func(t *testing.T) {
		p := NewCommandProvider(CommandConfig{Command: helperCommand("empty")})
		_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
		if err == nil {
			t.Fatal("expected error for empty stdout")
		}
	})

	t.Run("empty stdout includes stderr when present", func(t *testing.T) {
		p := NewCommandProvider(CommandConfig{Command: helperCommand("empty-with-stderr")})
		_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
		if err == nil || !strings.Contains(err.Error(), "nothing translated") {
			t.Fatalf("expected stderr snippet in error, got: %v", err)
		}
	})

	t.Run("non-zero exit includes trimmed stderr", func(t *testing.T) {
		p := NewCommandProvider(CommandConfig{Command: helperCommand("fail")})
		_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
		if err == nil {
			t.Fatal("expected error on non-zero exit")
		}
		if !strings.Contains(err.Error(), "backend crashed: missing model") {
			t.Errorf("error = %q, want trimmed stderr included", err.Error())
		}
	})

	t.Run("bounded stderr UTF-8 safe truncation", func(t *testing.T) {
		p := NewCommandProvider(CommandConfig{Command: helperCommand("big-stderr-fail")})
		_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
		if err == nil {
			t.Fatal("expected error on non-zero exit")
		}
		msg := err.Error()
		if !utf8.ValidString(msg) {
			t.Errorf("error message contains invalid UTF-8 after truncation")
		}
		if len(msg) > maxCommandStderrBytes+256 {
			t.Errorf("error message unexpectedly large: %d bytes", len(msg))
		}
	})
}

func TestCommandProvider_OversizedStdoutRejected(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	p := NewCommandProvider(CommandConfig{Command: helperCommand("big-stdout"), TimeoutSec: 5})
	_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
	if err == nil {
		t.Fatal("expected error for stdout exceeding maxResponseBody")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %q, want size limit error", err.Error())
	}
}

func TestCommandProvider_EarlyChildExitLargeStdinNoLeak(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	beforeGoroutines := runtime.NumGoroutine()
	p := NewCommandProvider(CommandConfig{Command: helperCommand("early-exit"), TimeoutSec: 5})

	// Larger than typical Linux pipe capacity (64 KiB) to verify writer doesn't block or leak.
	bigInput := strings.Repeat("hello world ", 32*1024)
	res, err := p.Translate(context.Background(), TranslationRequest{
		Text:       bigInput,
		SourceLang: "en",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.Translation != "fast-result" {
		t.Errorf("Translation = %q, want %q", res.Translation, "fast-result")
	}

	// Give runtime a moment to settle any unrelated goroutines.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= beforeGoroutines+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > beforeGoroutines+1 {
		t.Errorf("goroutine leak suspected: before=%d after=%d", beforeGoroutines, after)
	}
}

func TestCommandProvider_ContextCancelKillsProcessGroup(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	p := NewCommandProvider(CommandConfig{
		Command:    helperCommand("spawn-grandchild", pidFile),
		TimeoutSec: 10,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		_, err := p.Translate(ctx, TranslationRequest{Text: "hi", TargetLang: "zh"})
		errCh <- err
	}()

	// Wait for grandchild PID file to appear.
	var grandchildPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(pidFile)
		if err == nil && len(data) > 0 {
			pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
			if convErr == nil && pid > 0 {
				grandchildPID = pid
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if grandchildPID == 0 {
		t.Fatal("timed out waiting for grandchild to start")
	}
	if isProcessDead(grandchildPID) {
		t.Fatalf("expected grandchild pid %d to be alive before cancel", grandchildPID)
	}

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Translate err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Translate did not return after context cancellation")
	}

	// Verify grandchild in the process group was also terminated.
	killDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(killDeadline) {
		if isProcessDead(grandchildPID) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Errorf("grandchild pid %d still alive after process group termination", grandchildPID)
}

// isProcessDead reports whether pid has terminated (ESRCH or zombie/dead state
// in /proc/<pid>/stat when running inside a PID namespace whose PID 1 does not
// immediately reap reparented grandchildren).
func isProcessDead(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	stat := string(data)
	idx := strings.LastIndexByte(stat, ')')
	if idx < 0 || idx+2 >= len(stat) {
		return false
	}
	state := stat[idx+2]
	return state == 'Z' || state == 'X'
}

func TestCommandProvider_EscalatesSIGTERMToSIGKILLAndPerRequestTimeout(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	readyFile := filepath.Join(t.TempDir(), "ready")
	p := newCommandProviderWithOptions(
		CommandConfig{Command: helperCommand("ignore-sigterm", readyFile)},
		250*time.Millisecond,
		100*time.Millisecond,
	)

	start := time.Now()
	_, err := p.Translate(context.Background(), TranslationRequest{Text: "hi", TargetLang: "zh"})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want errors.Is(context.DeadlineExceeded)", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("SIGKILL escalation took too long: %v", elapsed)
	}
}

func TestCommandProvider_PreCanceledContextDoesNotSpawn(t *testing.T) {
	p := NewCommandProvider(CommandConfig{Command: []string{"/definitely/missing/binary"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := p.Translate(ctx, TranslationRequest{Text: "hi", TargetLang: "zh"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestCommandProvider_DirectiveHandlingAndTargetLang(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")

	p := NewCommandProvider(CommandConfig{
		Command: helperCommand("echo"),
		Model:   "argos-local",
	})

	t.Run("without instruction keeps DirectiveIgnored false", func(t *testing.T) {
		res, err := p.Translate(context.Background(), TranslationRequest{
			Text:       "hello",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.TargetLang != "zh" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "zh")
		}
		if res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = true, want false")
		}
		if res.DirectiveNotice != "" {
			t.Errorf("DirectiveNotice = %q, want empty", res.DirectiveNotice)
		}
	})

	t.Run("with instruction translates cleanly and marks DirectiveIgnored", func(t *testing.T) {
		res, err := p.Translate(context.Background(), TranslationRequest{
			Text:        "hello",
			SourceLang:  "en",
			TargetLang:  "zh",
			Instruction: "简写",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "[en->zh] hello" {
			t.Errorf("Translation = %q, want %q", res.Translation, "[en->zh] hello")
		}
		if res.TargetLang != "zh" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "zh")
		}
		if !res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = false, want true")
		}
		if res.DirectiveNotice != "offline provider: directive ignored" {
			t.Errorf("DirectiveNotice = %q, want %q", res.DirectiveNotice, "offline provider: directive ignored")
		}
	})

	t.Run("target override only reverts to DefaultTargetLang and marks DirectiveIgnored", func(t *testing.T) {
		res, err := p.Translate(context.Background(), TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "ja",
			DefaultTargetLang: "en",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "[auto->en] 你好" {
			t.Errorf("Translation = %q, want %q", res.Translation, "[auto->en] 你好")
		}
		if res.TargetLang != "en" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "en")
		}
		if !res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = false, want true")
		}
		if res.DirectiveNotice != "offline provider: directive ignored" {
			t.Errorf("DirectiveNotice = %q, want %q", res.DirectiveNotice, "offline provider: directive ignored")
		}
	})

	t.Run("target override and instruction both revert and mark DirectiveIgnored", func(t *testing.T) {
		res, err := p.Translate(context.Background(), TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "ja",
			DefaultTargetLang: "en",
			Instruction:       "简写",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "[auto->en] 你好" {
			t.Errorf("Translation = %q, want %q", res.Translation, "[auto->en] 你好")
		}
		if res.TargetLang != "en" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "en")
		}
		if !res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = false, want true")
		}
		if res.DirectiveNotice != "offline provider: directive ignored" {
			t.Errorf("DirectiveNotice = %q, want %q", res.DirectiveNotice, "offline provider: directive ignored")
		}
	})

	t.Run("explicit non-override when DefaultTargetLang equals TargetLang keeps DirectiveIgnored false", func(t *testing.T) {
		res, err := p.Translate(context.Background(), TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "ja",
			DefaultTargetLang: "ja",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "[auto->ja] 你好" {
			t.Errorf("Translation = %q, want %q", res.Translation, "[auto->ja] 你好")
		}
		if res.TargetLang != "ja" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "ja")
		}
		if res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = true, want false")
		}
		if res.DirectiveNotice != "" {
			t.Errorf("DirectiveNotice = %q, want empty", res.DirectiveNotice)
		}
	})
}
