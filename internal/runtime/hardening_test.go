package runtime

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/ipc"
	"github.com/y0n1d/trans-tui/internal/translator"
)

type funcTranslator func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error)

func (f funcTranslator) Translate(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
	return f(ctx, req)
}

func TestClientEnterInputModeChecksResponseOK(t *testing.T) {
	cases := []struct {
		name      string
		serverErr string
		wantSub   string
	}{
		{
			name:      "explicit error message",
			serverErr: "input mode unavailable",
			wantSub:   "input mode unavailable",
		},
		{
			name:      "empty error message fallback",
			serverErr: "",
			wantSub:   "enter_input_mode",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testProviderCfg("DEEPSEEK_API_KEY", "https://api.deepseek.com", "deepseek-flash")
			socketPath := tempSocketPath(t)

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			srv := ipc.NewServer(socketPath, func(ctx context.Context, req ipc.Request) ipc.Response {
				if req.Type == ipc.TypeStatus {
					return ipc.Response{
						Version:      ipc.ProtocolVersion,
						RequestID:    req.RequestID,
						OK:           true,
						Translation:  cfg.Fingerprint(),
						Capabilities: []string{ipc.CapDisplayText},
					}
				}
				if req.Type == ipc.TypeEnterInputMode {
					return ipc.Response{
						Version:   ipc.ProtocolVersion,
						RequestID: req.RequestID,
						OK:        false,
						Error:     tc.serverErr,
					}
				}
				return ipc.Response{Version: ipc.ProtocolVersion, RequestID: req.RequestID, OK: false, Error: "unexpected"}
			})
			if err := srv.Listen(ctx); err != nil {
				t.Fatalf("Listen: %v", err)
			}
			go func() { _ = srv.Serve(ctx) }()

			var stdout bytes.Buffer
			err := clientExchange(&stdout, socketPath, "", true, false, cfg)
			if err == nil {
				t.Fatal("clientExchange must return an error when enter_input_mode responds OK=false")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestIPCHandlerFullChannelRespectsContextCancel(t *testing.T) {
	cases := []struct {
		name string
		req  ipc.Request
	}{
		{
			name: "enter_input_mode",
			req: ipc.Request{
				Version:   ipc.ProtocolVersion,
				Type:      ipc.TypeEnterInputMode,
				RequestID: "req-input",
			},
		},
		{
			name: "display_text",
			req: ipc.Request{
				Version:   ipc.ProtocolVersion,
				Type:      ipc.TypeDisplayText,
				RequestID: "req-display",
				Text:      "ocr text",
			},
		},
		{
			name: "translate_started_blocked",
			req: ipc.Request{
				Version:    ipc.ProtocolVersion,
				Type:       ipc.TypeTranslate,
				RequestID:  "req-trans",
				Text:       "hello",
				SourceLang: "auto",
				TargetLang: "auto",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubTranslator{
				result: translator.TranslationResult{Translation: "ok", Provider: "p", Model: "m"},
			}
			svc := core.NewService(stub)
			// Unbuffered channel with no receiver simulates a full ipcCh during
			// startup/shutdown.
			ch := make(chan tea.Msg)
			handler := newIPCHandler(config.DefaultConfig(), svc, ch)

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan ipc.Response, 1)
			go func() {
				done <- handler(ctx, tc.req)
			}()

			// Cancel while handler is blocked trying to send on ch.
			time.Sleep(10 * time.Millisecond)
			cancel()

			select {
			case resp := <-done:
				if tc.req.Type != ipc.TypeTranslate && resp.OK {
					t.Errorf("expected OK=false when send aborted by ctx.Done, got OK=true")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("IPC handler blocked forever on full ipcCh after ctx cancellation")
			}
		})
	}
}

func TestIPCHandlerTranslateResultBlockedOnFullChannelRespectsCancel(t *testing.T) {
	stub := &stubTranslator{
		result: translator.TranslationResult{Translation: "ok", Provider: "p", Model: "m"},
	}
	svc := core.NewService(stub)
	// Capacity 1 lets TranslationStartedMsg fit, then TranslationResultMsg hits
	// the full channel.
	ch := make(chan tea.Msg, 1)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan ipc.Response, 1)
	go func() {
		done <- handler(ctx, ipc.Request{
			Version:    ipc.ProtocolVersion,
			Type:       ipc.TypeTranslate,
			RequestID:  "req-result-full",
			Text:       "hello",
			SourceLang: "auto",
			TargetLang: "auto",
		})
	}()

	time.Sleep(10 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("IPC handler blocked forever sending TranslationResultMsg on full ipcCh")
	}
}

func TestIPCHandlerStartedOrderingUnderConcurrentSupersession(t *testing.T) {
	svc := core.NewService(funcTranslator(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
		select {
		case <-time.After(2 * time.Millisecond):
			return translator.TranslationResult{
				Translation: "tx:" + req.Text,
				Provider:    "fake",
				Model:       "m",
			}, nil
		case <-ctx.Done():
			return translator.TranslationResult{}, ctx.Err()
		}
	}))

	const requests = 32
	ch := make(chan tea.Msg, requests*3)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		id := fmt.Sprintf("req-%02d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			handler(context.Background(), ipc.Request{
				Version:    ipc.ProtocolVersion,
				Type:       ipc.TypeTranslate,
				RequestID:  id,
				Text:       id,
				SourceLang: "auto",
				TargetLang: "auto",
			})
		}()
	}
	close(start)
	wg.Wait()
	close(ch)

	var lastStarted string
	startedCount := 0
	outcomeCount := 0
	for msg := range ch {
		switch m := msg.(type) {
		case core.TranslationStartedMsg:
			startedCount++
			lastStarted = m.RequestID
		case core.TranslationResultMsg:
			outcomeCount++
			if m.RequestID != lastStarted {
				t.Fatalf("TranslationResultMsg(%q) arrived after TranslationStartedMsg(%q): stale result leaked or started reordered",
					m.RequestID, lastStarted)
			}
		case core.TranslationErrorMsg:
			outcomeCount++
			if m.RequestID != lastStarted {
				t.Fatalf("TranslationErrorMsg(%q) arrived after TranslationStartedMsg(%q): stale error leaked or started reordered",
					m.RequestID, lastStarted)
			}
		default:
			t.Fatalf("unexpected msg type %T", msg)
		}
	}

	if startedCount != requests {
		t.Errorf("startedCount = %d, want %d", startedCount, requests)
	}
	if outcomeCount == 0 {
		t.Error("expected at least one outcome message for the final winning request")
	}
}

func TestAcquireIPCServerConcurrentLaunchFallsBackToClient(t *testing.T) {
	cfg := testProviderCfg("DEEPSEEK_API_KEY", "https://api.deepseek.com", "deepseek-flash")
	socketPath := tempSocketPath(t)

	svc := core.NewService(funcTranslator(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
		return translator.TranslationResult{
			Translation: "concurrent-ok",
			Provider:    "openai-compatible",
			Model:       "test-model",
		}, nil
	}))

	const launchers = 12
	start := make(chan struct{})

	var servers atomic.Int32
	var clients atomic.Int32
	var winnerMu sync.Mutex
	var winnerCancel context.CancelFunc
	var winnerDone <-chan struct{}

	var wg sync.WaitGroup
	for i := 0; i < launchers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			ipcCh := make(chan tea.Msg, launchers*3)
			handler := newIPCHandler(cfg, svc, ipcCh)

			<-start
			srvDone, becameServer, err := acquireIPCServer(ctx, socketPath, handler, 2*time.Second)
			if err != nil {
				cancel()
				t.Errorf("acquireIPCServer error: %v", err)
				return
			}
			if becameServer {
				servers.Add(1)
				winnerMu.Lock()
				winnerCancel = cancel
				winnerDone = srvDone
				winnerMu.Unlock()
				return
			}
			cancel()
			clients.Add(1)

			var stdout bytes.Buffer
			if err := clientExchange(&stdout, socketPath, "hello", false, false, cfg); err != nil {
				t.Errorf("clientExchange after losing startup race: %v", err)
				return
			}
			if stdout.String() != "concurrent-ok\n" {
				t.Errorf("client stdout = %q, want %q", stdout.String(), "concurrent-ok\n")
			}
		}()
	}

	close(start)
	wg.Wait()

	if got := servers.Load(); got != 1 {
		t.Fatalf("servers = %d, want 1", got)
	}
	if got := clients.Load(); got != launchers-1 {
		t.Fatalf("clients = %d, want %d", got, launchers-1)
	}

	winnerCancel()
	select {
	case <-winnerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("winner server did not shut down")
	}

	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("socket file still exists after shutdown: %v", err)
	}
}

func TestAcquireIPCServerTakesOverAfterLockReleased(t *testing.T) {
	socketPath := tempSocketPath(t)
	lockPath := socketPath + ".lock"

	// Simulate an exiting server that holds the lock briefly before releasing it.
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatalf("open lock: %v", err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lockFile.Close()
		t.Fatalf("flock: %v", err)
	}

	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	srvDone, becameServer, err := acquireIPCServer(ctx, socketPath, echoHandler, 2*time.Second)
	if err != nil {
		cancel()
		t.Fatalf("acquireIPCServer: %v", err)
	}
	if !becameServer {
		cancel()
		t.Fatal("expected to become server once previous lock was released")
	}

	cancel()
	select {
	case <-srvDone:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down cleanly")
	}
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("socket file still exists after shutdown: %v", err)
	}
}

// TestRunServerHasNoOSExit guards against bypassing defer cancel() / socket
// cleanup inside runServer: errors must be returned so Run() exits only after
// all defers complete.
func TestRunServerHasNoOSExit(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "lifecycle.go", nil, 0)
	if err != nil {
		t.Fatalf("parse lifecycle.go: %v", err)
	}

	var foundRunServer bool
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runServer" {
			continue
		}
		foundRunServer = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if ok && ident.Name == "os" && sel.Sel.Name == "Exit" {
				t.Errorf("runServer calls os.Exit at %v; return an error instead so defer cleanup runs", fset.Position(call.Pos()))
			}
			return true
		})
	}
	if !foundRunServer {
		t.Fatal("runServer function not found in lifecycle.go")
	}
}

func TestRunServerReturnsProviderErrorWithoutExiting(t *testing.T) {
	cfg := config.Config{
		Provider: config.ProviderConfig{
			Type: "nonexistent-provider",
		},
		SocketPath: tempSocketPath(t),
	}
	var stdout bytes.Buffer
	err := runServer(&stdout, "hello", false, false, cfg)
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
	if !strings.Contains(err.Error(), "unknown provider type") {
		t.Errorf("error = %v, want unknown provider type error", err)
	}
}

func TestNewTUIModelWiresContextForCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{}, 1)
	svc := core.NewService(funcTranslator(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return translator.TranslationResult{}, ctx.Err()
	}))

	cfg := config.DefaultConfig()
	model := newTUIModel(ctx, svc, "hello runtime", false, false, cfg)

	nextModel, schedCmd := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if schedCmd == nil {
		t.Fatal("expected initial translation schedule cmd on first WindowSizeMsg")
	}
	_, translateCmd := nextModel.Update(schedCmd())
	if translateCmd == nil {
		t.Fatal("expected initial translation cmd from InitialTranslationMsg")
	}

	msgCh := make(chan tea.Msg, 1)
	go func() {
		msgCh <- translateCmd()
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for TUI translation to start")
	}

	cancel()

	select {
	case msg := <-msgCh:
		errMsg, ok := msg.(core.TranslationErrorMsg)
		if !ok {
			t.Fatalf("cancelled translation produced %T, want core.TranslationErrorMsg", msg)
		}
		if !strings.Contains(errMsg.Error, context.Canceled.Error()) {
			t.Errorf("error = %q, want substring %q", errMsg.Error, context.Canceled.Error())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelling runtime context did not cancel in-flight TUI translation")
	}
}
