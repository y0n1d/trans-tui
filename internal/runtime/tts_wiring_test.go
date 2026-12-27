package runtime

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
	"github.com/y0n1d/trans-tui/internal/tts"
	"github.com/y0n1d/trans-tui/ui/tui"
)

type spySpeaker struct {
	stopStarted  atomic.Bool
	stopFinished atomic.Bool
	stopDelay    time.Duration
}

func (s *spySpeaker) Speak(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (s *spySpeaker) Stop() error {
	s.stopStarted.Store(true)
	if s.stopDelay > 0 {
		time.Sleep(s.stopDelay)
	}
	s.stopFinished.Store(true)
	return nil
}

func TestNewTUIModelWiresTTSSpeakerFromConfig(t *testing.T) {
	stub := &stubTranslator{
		result: translator.TranslationResult{Translation: "ok", Provider: "p", Model: "m"},
	}
	svc := core.NewService(stub)

	t.Run("empty tts.command leaves speaker nil", func(t *testing.T) {
		cfg := config.DefaultConfig()
		if sp := newSpeaker(cfg); sp != nil {
			t.Fatalf("newSpeaker with empty command = %T, want nil", sp)
		}

		model := newTUIModel(context.Background(), svc, "", false, false, cfg)
		updated, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		updated, _ = updated.Update(core.DisplayTextMsg{RequestID: "1", Text: "hello world"})
		updated, _ = updated.Update(tea.KeyPressMsg{Text: ".", Code: '.'})

		view := updated.(tui.Model).View().Content
		if !strings.Contains(view, "TTS not configured") {
			t.Errorf("expected unconfigured notice in view, got:\n%s", view)
		}
	})

	t.Run("configured tts.command wires real CommandSpeaker", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "spoken.txt")
		cfg := config.DefaultConfig()
		cfg.TTS.Command = []string{"sh", "-c", "cat > " + outPath}

		model := newTUIModel(context.Background(), svc, "", false, false, cfg)
		updated, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		updated, _ = updated.Update(core.DisplayTextMsg{RequestID: "1", Text: "hello runtime tts"})
		_, speakCmd := updated.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		if speakCmd == nil {
			t.Fatal("expected non-nil speak cmd when tts.command is configured")
		}
		_ = speakCmd()

		data, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read spoken output: %v", err)
		}
		if got := string(data); got != "hello runtime tts" {
			t.Errorf("spoken output = %q, want %q", got, "hello runtime tts")
		}
	})
}

func TestRunTUIWithShutdownStopsSpeakerSynchronously(t *testing.T) {
	t.Run("normal quit awaits speaker.Stop before returning", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sp := &spySpeaker{stopDelay: 30 * time.Millisecond}
		svc := core.NewService(&stubTranslator{})
		cfg := config.DefaultConfig()
		m := newTUIModelWithSpeaker(ctx, svc, "", false, false, cfg, sp)

		var out bytes.Buffer
		p := tea.NewProgram(m,
			tea.WithoutSignalHandler(),
			tea.WithInput(nil),
			tea.WithOutput(&out),
			tea.WithoutRenderer(),
		)

		ipcCh := make(chan tea.Msg)
		done := make(chan error, 1)
		go func() {
			done <- runTUIWithShutdown(ctx, ipcCh, sp, p)
		}()

		p.Quit()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("runTUIWithShutdown returned error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for runTUIWithShutdown")
		}

		if !sp.stopStarted.Load() || !sp.stopFinished.Load() {
			t.Fatalf("expected synchronous speaker.Stop completion before return: started=%v finished=%v",
				sp.stopStarted.Load(), sp.stopFinished.Load())
		}
	})

	t.Run("context cancel stops and reaps real TTS subprocess before returning", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		pidFile := filepath.Join(t.TempDir(), "tts.pid")
		// Spawn a subprocess that writes its PID and sleeps until terminated.
		sp := tts.NewCommandSpeaker([]string{"sh", "-c", "echo $$ > " + pidFile + "; exec sleep 30"})

		speakErrCh := make(chan error, 1)
		go func() {
			speakErrCh <- sp.Speak(ctx, "hello")
		}()

		// Wait until the subprocess has started and written its PID.
		var pid int
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			raw, err := os.ReadFile(pidFile)
			if err == nil {
				if n, parseErr := strconv.Atoi(strings.TrimSpace(string(raw))); parseErr == nil && n > 0 {
					pid = n
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		if pid == 0 {
			t.Fatal("timed out waiting for TTS subprocess to write PID")
		}

		svc := core.NewService(&stubTranslator{})
		cfg := config.DefaultConfig()
		m := newTUIModelWithSpeaker(ctx, svc, "", false, false, cfg, sp)

		var out bytes.Buffer
		p := tea.NewProgram(m,
			tea.WithoutSignalHandler(),
			tea.WithInput(nil),
			tea.WithOutput(&out),
			tea.WithoutRenderer(),
		)

		ipcCh := make(chan tea.Msg)
		done := make(chan error, 1)
		go func() {
			done <- runTUIWithShutdown(ctx, ipcCh, sp, p)
		}()

		// Cancel context (same path as SIGINT/SIGTERM/SIGHUP).
		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("runTUIWithShutdown returned error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for runTUIWithShutdown on cancel")
		}

		// By the time runTUIWithShutdown returns, the child process must already
		// be dead and reaped (ESRCH).
		if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
			t.Errorf("TTS subprocess pid %d still alive after shutdown: kill(0) = %v", pid, err)
		}

		select {
		case <-speakErrCh:
		case <-time.After(2 * time.Second):
			t.Fatal("Speak goroutine did not exit after shutdown")
		}
	})
}
