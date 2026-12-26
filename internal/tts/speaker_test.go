package tts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func waitForFile(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			return string(data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for file %s", path)
	return ""
}

// isProcessDead reports whether pid has terminated. On a host with a reaping
// PID 1, kill(pid, 0) returns ESRCH; inside a container/sandbox PID namespace
// where PID 1 does not reap reparented grandchildren, a SIGKILL'd grandchild
// enters state 'Z' (zombie) while kill(pid, 0) still returns 0. An unkilled
// grandchild remains in a live state (e.g. 'S'/'R') and returns false.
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

func waitForPIDDead(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if isProcessDead(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected process %d to be dead (ESRCH or Z), still alive", pid)
}

func TestCommandSpeaker_ValidationAndDefensiveCopy(t *testing.T) {
	cases := []struct {
		name string
		cmd  []string
	}{
		{name: "nil slice", cmd: nil},
		{name: "empty slice", cmd: []string{}},
		{name: "empty command[0]", cmd: []string{""}},
		{name: "whitespace command[0]", cmd: []string{"   \t\n ", "arg"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewCommandSpeaker(tc.cmd)
			if err := s.Speak(context.Background(), "hello"); err == nil {
				t.Fatalf("expected validation error for %v, got nil", tc.cmd)
			}
		})
	}

	var nilSpeaker *CommandSpeaker
	if err := nilSpeaker.Speak(context.Background(), "hello"); err == nil {
		t.Fatal("expected error for nil speaker")
	}
	if err := nilSpeaker.Stop(); err != nil {
		t.Fatalf("expected nil from nilSpeaker.Stop(), got %v", err)
	}

	// Verify defensive copy: mutating caller's slice does not affect speaker.
	outPath := filepath.Join(t.TempDir(), "out.txt")
	orig := []string{"sh", "-c", `cat > "$1"`, "tts-test", outPath}
	s := NewCommandSpeaker(orig)
	orig[0] = "nonexistent-mutated-binary"
	orig[4] = "/invalid/path"

	if err := s.Speak(context.Background(), "immutable"); err != nil {
		t.Fatalf("Speak failed after caller mutated slice: %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(got) != "immutable" {
		t.Fatalf("got %q, want %q", string(got), "immutable")
	}
}

func TestCommandSpeaker_StartFailure(t *testing.T) {
	s := NewCommandSpeaker([]string{"/nonexistent-trans-tui-tts-binary"})
	err := s.Speak(context.Background(), "hello")
	if err == nil {
		t.Fatal("expected error when starting nonexistent binary")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("expected start error, not context.Canceled: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop after start failure returned %v", err)
	}
}

func TestCommandSpeaker_StdinDeliveryImmediateEOFAndBrokenPipe(t *testing.T) {
	t.Run("exact UTF-8 and shell metacharacters without shell injection", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "stdin.txt")
		s := NewCommandSpeaker([]string{"sh", "-c", `cat > "$1"`, "tts-test", outPath})

		want := "Hello, 世界! 🌍\nLine 2: $(touch /tmp/should-not-exist) 'single' \"double\" ; | &\n"
		if err := s.Speak(context.Background(), want); err != nil {
			t.Fatalf("Speak returned error: %v", err)
		}
		got, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read stdin capture: %v", err)
		}
		if string(got) != want {
			t.Fatalf("captured stdin mismatch:\ngot:  %q\nwant: %q", string(got), want)
		}
	})

	t.Run("empty input delivers immediate EOF", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "empty.txt")
		s := NewCommandSpeaker([]string{"sh", "-c", `cat > "$1"`, "tts-test", outPath})
		if err := s.Speak(context.Background(), ""); err != nil {
			t.Fatalf("Speak(\"\") returned error: %v", err)
		}
		got, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("expected empty file, got %q", string(got))
		}
	})

	t.Run("large stdin payload with early-exiting child does not fail or hang", func(t *testing.T) {
		// Child exits 0 immediately without reading stdin; payload exceeds 64 KiB Linux pipe buffer.
		s := NewCommandSpeaker([]string{"sh", "-c", "exit 0"})
		largeText := strings.Repeat("早安世界-hello-tts-payload-", 8192) // > 200 KiB
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := s.Speak(ctx, largeText); err != nil {
			t.Fatalf("expected clean exit 0 despite early close/EPIPE, got: %v", err)
		}
	})
}

func TestCommandSpeaker_StdoutDiscardedAndStderrBounded(t *testing.T) {
	t.Run("exit 0 succeeds despite noisy stdout and >4KiB stderr", func(t *testing.T) {
		script := `
			head -c 16384 /dev/zero | tr '\0' 'O'
			head -c 16384 /dev/zero | tr '\0' 'E' >&2
			exit 0
		`
		s := NewCommandSpeaker([]string{"sh", "-c", script})
		if err := s.Speak(context.Background(), "hello"); err != nil {
			t.Fatalf("expected nil on exit 0 with noisy stdout/stderr, got: %v", err)
		}
	})

	t.Run("non-zero exit includes exit status and trimmed stderr", func(t *testing.T) {
		s := NewCommandSpeaker([]string{"sh", "-c", `printf '  audio sink unavailable  \n\n' >&2; exit 7`})
		err := s.Speak(context.Background(), "hello")
		if err == nil {
			t.Fatal("expected error for exit status 7")
		}
		if !strings.Contains(err.Error(), "exit status 7") {
			t.Fatalf("expected exit status in error, got: %v", err)
		}
		if !strings.Contains(err.Error(), "audio sink unavailable") {
			t.Fatalf("expected stderr snippet in error, got: %v", err)
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
			t.Fatalf("expected wrapped *exec.ExitError with code 7, got: %v", err)
		}
	})

	t.Run("non-zero exit caps stderr at 4 KiB", func(t *testing.T) {
		// Emit 16 KiB of stderr starting with a recognizable marker.
		script := `
			printf 'ERR_PREFIX:' >&2
			head -c 16384 /dev/zero | tr '\0' 'X' >&2
			printf ':ERR_SUFFIX' >&2
			exit 2
		`
		s := NewCommandSpeaker([]string{"sh", "-c", script})
		err := s.Speak(context.Background(), "hello")
		if err == nil {
			t.Fatal("expected error on exit 2")
		}
		msg := err.Error()
		if !strings.Contains(msg, "ERR_PREFIX:") {
			t.Fatalf("expected stderr prefix in error, got len=%d", len(msg))
		}
		if strings.Contains(msg, ":ERR_SUFFIX") {
			t.Fatal("expected stderr beyond 4 KiB cap to be truncated")
		}
		// Extract the stderr section after "): ".
		idx := strings.Index(msg, "): ")
		if idx < 0 {
			t.Fatalf("unexpected error format: %q", msg[:min(len(msg), 120)])
		}
		captured := msg[idx+3:]
		if len(captured) > maxStderrBytes {
			t.Fatalf("stderr snippet length %d exceeds cap %d", len(captured), maxStderrBytes)
		}
		if len(captured) != maxStderrBytes {
			t.Fatalf("stderr snippet length %d, expected exact cap %d", len(captured), maxStderrBytes)
		}
	})

	t.Run("non-zero exit with empty stderr", func(t *testing.T) {
		s := NewCommandSpeaker([]string{"sh", "-c", "exit 3"})
		err := s.Speak(context.Background(), "hello")
		if err == nil {
			t.Fatal("expected error on exit 3")
		}
		if !strings.Contains(err.Error(), "exit status 3") {
			t.Fatalf("expected exit status 3, got: %v", err)
		}
	})
}

func TestLimitedBuffer_UTF8Truncation(t *testing.T) {
	b := newLimitedBuffer(5)
	// "a" (1 byte) + "中" (3 bytes) + "文" (3 bytes) = 7 bytes; cap 5 cuts inside "文".
	n, err := b.Write([]byte("a中文"))
	if err != nil || n != 7 {
		t.Fatalf("Write returned (%d, %v), want (7, nil)", n, err)
	}
	got := b.String()
	if !utf8.ValidString(got) {
		t.Fatalf("expected valid UTF-8 after truncation, got %q", got)
	}
	if got != "a中" {
		t.Fatalf("got %q, want %q", got, "a中")
	}
}

func TestCommandSpeaker_GracefulSIGTERMOnProcessGroup(t *testing.T) {
	dir := t.TempDir()
	readyPath := filepath.Join(dir, "ready")
	markerPath := filepath.Join(dir, "trapped")

	script := `
		trap 'printf "cleaned" > "$2"; exit 0' TERM
		printf "ready" > "$1"
		sleep 30 &
		wait $!
	`
	s := NewCommandSpeaker([]string{"sh", "-c", script, "tts-test", readyPath, markerPath})

	speakErrCh := make(chan error, 1)
	go func() {
		speakErrCh <- s.Speak(context.Background(), "graceful test")
	}()

	waitForFile(t, readyPath, 3*time.Second)

	if err := s.Stop(); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}

	// Marker must exist immediately after Stop() returns (synchronous wait/reap).
	marker, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("expected TERM trap marker file to exist after Stop(): %v", err)
	}
	if string(marker) != "cleaned" {
		t.Fatalf("marker content = %q, want %q", string(marker), "cleaned")
	}

	select {
	case err := <-speakErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from stopped Speak, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Speak to return after Stop()")
	}
}

func TestCommandSpeaker_SIGKILLEscalationAndGrandchildCleanup(t *testing.T) {
	dir := t.TempDir()
	readyPath := filepath.Join(dir, "ready")
	pidPath := filepath.Join(dir, "grandchild.pid")

	// Ignore TERM in both parent shell and inherited sleep grandchild.
	script := `
		trap '' TERM
		sleep 60 &
		gpid=$!
		printf '%s' "$gpid" > "$2"
		printf 'ready' > "$1"
		wait "$gpid"
	`
	s := NewCommandSpeaker([]string{"sh", "-c", script, "tts-test", readyPath, pidPath})

	speakErrCh := make(chan error, 1)
	go func() {
		speakErrCh <- s.Speak(context.Background(), "stubborn process")
	}()

	waitForFile(t, readyPath, 3*time.Second)
	rawPID := strings.TrimSpace(waitForFile(t, pidPath, 3*time.Second))
	gpid, err := strconv.Atoi(rawPID)
	if err != nil || gpid <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", rawPID, err)
	}

	// Confirm grandchild is alive (neither ESRCH nor zombie) before Stop().
	if isProcessDead(gpid) {
		t.Fatalf("expected grandchild %d to be alive before Stop()", gpid)
	}

	start := time.Now()
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}
	elapsed := time.Since(start)

	if elapsed < 150*time.Millisecond {
		t.Fatalf("Stop returned too quickly (%v); expected ~200ms SIGTERM grace period before SIGKILL", elapsed)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("Stop took too long (%v); expected SIGKILL escalation right after grace period", elapsed)
	}

	// Verify grandchild process is dead (ESRCH).
	waitForPIDDead(t, gpid, 1*time.Second)

	select {
	case err := <-speakErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from Speak after SIGKILL, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Speak to return")
	}
}

func TestCommandSpeaker_SupersedingSpeakInterruptsAndReapsPrevious(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "playback.lock")
	readyPath := filepath.Join(dir, "first.ready")
	outPath := filepath.Join(dir, "second.out")

	// Script simulates a downstream player that owns a lock/PID file.
	// - If lock already exists on startup, fail immediately with exit 42 (overlap!).
	// - Input "first": create lock, trap TERM to remove lock cleanly, wait.
	// - Input "second": create lock, record input, remove lock, exit 0.
	script := `
		lock="$1"
		ready="$2"
		out="$3"
		if [ -e "$lock" ]; then
			printf 'OVERLAP DETECTED\n' >&2
			exit 42
		fi
		printf '%s' "$$" > "$lock"
		trap 'rm -f "$lock"; exit 0' TERM
		text=$(cat)
		if [ "$text" = "first" ]; then
			printf 'ready' > "$ready"
			sleep 30 &
			wait $!
		else
			printf '%s' "$text" > "$out"
			rm -f "$lock"
		fi
	`
	s := NewCommandSpeaker([]string{"sh", "-c", script, "tts-test", lockPath, readyPath, outPath})

	firstErrCh := make(chan error, 1)
	go func() {
		firstErrCh <- s.Speak(context.Background(), "first")
	}()

	waitForFile(t, readyPath, 3*time.Second)

	// Calling Speak #2 must synchronously stop & reap #1 before starting #2.
	if err := s.Speak(context.Background(), "second"); err != nil {
		t.Fatalf("superseding Speak #2 failed (possible overlap): %v", err)
	}

	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read second output: %v", err)
	}
	if string(got) != "second" {
		t.Fatalf("second output = %q, want %q", string(got), "second")
	}

	select {
	case err := <-firstErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected Speak #1 to return context.Canceled, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Speak #1 to return")
	}
}

func TestCommandSpeaker_ContextCancellationCleansUpProcessGroup(t *testing.T) {
	t.Run("active run cancelled via ctx.Done", func(t *testing.T) {
		dir := t.TempDir()
		readyPath := filepath.Join(dir, "ready")
		pidPath := filepath.Join(dir, "grandchild.pid")

		script := `
			trap '' TERM
			sleep 60 &
			gpid=$!
			printf '%s' "$gpid" > "$2"
			printf 'ready' > "$1"
			wait "$gpid"
		`
		s := newCommandSpeakerWithTimeout([]string{"sh", "-c", script, "tts-test", readyPath, pidPath}, 80*time.Millisecond)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		errCh := make(chan error, 1)
		go func() {
			errCh <- s.Speak(ctx, "cancel me")
		}()

		waitForFile(t, readyPath, 3*time.Second)
		rawPID := strings.TrimSpace(waitForFile(t, pidPath, 3*time.Second))
		gpid, err := strconv.Atoi(rawPID)
		if err != nil || gpid <= 0 {
			t.Fatalf("invalid grandchild pid %q: %v", rawPID, err)
		}

		cancel()

		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for Speak to return after ctx cancel")
		}

		waitForPIDDead(t, gpid, 1*time.Second)
	})

	t.Run("already cancelled context does not launch process", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "should-not-exist")
		s := NewCommandSpeaker([]string{"sh", "-c", `printf 'ran' > "$1"`, "tts-test", markerPath})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := s.Speak(ctx, "hello")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		if _, statErr := os.Stat(markerPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("command should not have run for pre-cancelled context, stat err=%v", statErr)
		}
	})

	t.Run("deadline exceeded context returns context.Canceled", func(t *testing.T) {
		s := newCommandSpeakerWithTimeout([]string{"sh", "-c", "sleep 30"}, 50*time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		err := s.Speak(ctx, "timeout")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected error matching context.Canceled on ctx.Done(), got: %v", err)
		}
	})
}

func TestCommandSpeaker_StopIdleAndConcurrencyStress(t *testing.T) {
	// Stop when idle and repeated Stop calls are safe.
	idle := NewCommandSpeaker([]string{"sh", "-c", "exit 0"})
	for i := 0; i < 3; i++ {
		if err := idle.Stop(); err != nil {
			t.Fatalf("idle Stop #%d returned %v", i, err)
		}
	}

	// Stress concurrent Speak, Stop, and ctx cancellation under -race.
	s := newCommandSpeakerWithTimeout([]string{"sh", "-c", `cat >/dev/null; sleep 0.2`}, 50*time.Millisecond)

	const workers = 10
	const iterations = 4
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iterations)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				if (w+i)%3 == 0 {
					if err := s.Stop(); err != nil {
						errCh <- fmt.Errorf("worker %d iter %d Stop: %w", w, i, err)
					}
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
				err := s.Speak(ctx, fmt.Sprintf("worker-%d-iter-%d", w, i))
				cancel()
				if err != nil && !errors.Is(err, context.Canceled) {
					errCh <- fmt.Errorf("worker %d iter %d Speak unexpected err: %w", w, i, err)
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Error(err)
	}

	if err := s.Stop(); err != nil {
		t.Fatalf("final Stop returned %v", err)
	}
}
