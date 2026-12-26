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
	"github.com/y0n1d/trans-tui/ui/tui"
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

	startedSeqByReq := make(map[string]uint64, requests)
	reqBySeq := make(map[uint64]string, requests)
	outcomeCount := 0

	cfg := config.DefaultConfig()
	model := newTUIModel(context.Background(), svc, "", false, false, cfg)
	nextModel, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	model = nextModel.(tui.Model)

	for msg := range ch {
		switch m := msg.(type) {
		case core.TranslationStartedMsg:
			if m.Seq == 0 || m.Seq > requests {
				t.Fatalf("TranslationStartedMsg(%q) seq=%d out of [1,%d]", m.RequestID, m.Seq, requests)
			}
			if prev, dup := reqBySeq[m.Seq]; dup {
				t.Fatalf("duplicate seq %d for %q and %q", m.Seq, prev, m.RequestID)
			}
			startedSeqByReq[m.RequestID] = m.Seq
			reqBySeq[m.Seq] = m.RequestID
		case core.TranslationResultMsg:
			outcomeCount++
			if m.Seq == 0 {
				t.Fatalf("TranslationResultMsg(%q) missing Seq", m.RequestID)
			}
			if wantReq, ok := reqBySeq[m.Seq]; ok && wantReq != m.RequestID {
				t.Fatalf("TranslationResultMsg seq=%d RequestID=%q, want %q", m.Seq, m.RequestID, wantReq)
			}
		case core.TranslationErrorMsg:
			outcomeCount++
			if m.Seq == 0 {
				t.Fatalf("TranslationErrorMsg(%q) missing Seq", m.RequestID)
			}
		default:
			t.Fatalf("unexpected msg type %T", msg)
		}

		updated, _ := model.Update(msg)
		model = updated.(tui.Model)
	}

	if len(startedSeqByReq) != requests {
		t.Errorf("startedCount = %d, want %d", len(startedSeqByReq), requests)
	}
	if outcomeCount == 0 {
		t.Error("expected at least one outcome message for the final winning request")
	}
	if model.Loading {
		t.Fatal("model.Loading stuck true after draining concurrent IPC burst")
	}
	if len(model.Records) == 0 {
		t.Fatal("expected at least the final winning record in model.Records")
	}
	winnerReq := reqBySeq[requests]
	lastRec := model.Records[len(model.Records)-1]
	if lastRec.ID != winnerReq || lastRec.Translation != "tx:"+winnerReq {
		t.Fatalf("last record = %+v, want winning request %q", lastRec, winnerReq)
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
	var succeeded atomic.Int32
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
				// Concurrent TypeTranslate clients legitimately race under
				// Service's latest-wins policy; only ErrSuperseded is expected.
				if strings.Contains(err.Error(), core.ErrSuperseded.Error()) {
					return
				}
				t.Errorf("clientExchange after losing startup race: %v", err)
				return
			}
			if stdout.String() != "concurrent-ok\n" {
				t.Errorf("client stdout = %q, want %q", stdout.String(), "concurrent-ok\n")
				return
			}
			succeeded.Add(1)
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
	if got := succeeded.Load(); got < 1 {
		t.Fatalf("succeeded clients = %d, want >= 1", got)
	}

	// Verify the winning server remains healthy for a standalone follow-up request.
	var followUp bytes.Buffer
	if err := clientExchange(&followUp, socketPath, "hello", false, false, cfg); err != nil {
		t.Fatalf("follow-up clientExchange failed: %v", err)
	}
	if followUp.String() != "concurrent-ok\n" {
		t.Fatalf("follow-up stdout = %q, want %q", followUp.String(), "concurrent-ok\n")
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

func TestRuntimeBidirectionalIPCAndTUISupersession(t *testing.T) {
	t.Run("TUI supersedes IPC while IPC TranslationStartedMsg is delayed", func(t *testing.T) {
		for _, startedBeforeResult := range []bool{true, false} {
			name := "delayed Started arrives before TUI Result"
			if !startedBeforeResult {
				name = "delayed Started arrives after TUI Result"
			}
			t.Run(name, func(t *testing.T) {
				ipcStarted := make(chan struct{}, 1)
				svc := core.NewService(funcTranslator(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
					if req.Text == "ipc-old" {
						select {
						case ipcStarted <- struct{}{}:
						default:
						}
						<-ctx.Done()
						return translator.TranslationResult{}, ctx.Err()
					}
					return translator.TranslationResult{
						Translation: "tui-win",
						Provider:    "fake",
						Model:       "m",
					}, nil
				}))

				cfg := config.DefaultConfig()
				ipcCh := make(chan tea.Msg, 8)
				handler := newIPCHandler(cfg, svc, ipcCh)

				model := newTUIModel(context.Background(), svc, "", false, false, cfg)
				updated, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
				model = updated.(tui.Model)

				// 1. IPC request enters Service (Seq=1) and queues TranslationStartedMsg
				// on ipcCh, but it has not been delivered to the TUI yet.
				ipcRespCh := make(chan ipc.Response, 1)
				go func() {
					ipcRespCh <- handler(context.Background(), ipc.Request{
						Version:    ipc.ProtocolVersion,
						Type:       ipc.TypeTranslate,
						RequestID:  "ipc-1",
						Text:       "ipc-old",
						SourceLang: "en",
						TargetLang: "zh",
					})
				}()

				select {
				case <-ipcStarted:
				case <-time.After(2 * time.Second):
					t.Fatal("timed out waiting for IPC translation to start")
				}

				var delayedStarted core.TranslationStartedMsg
				select {
				case msg := <-ipcCh:
					var ok bool
					delayedStarted, ok = msg.(core.TranslationStartedMsg)
					if !ok || delayedStarted.Seq != 1 {
						t.Fatalf("ipcCh first msg = %#v, want TranslationStartedMsg{Seq:1}", msg)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("timed out waiting for IPC TranslationStartedMsg")
				}

				// 2. Before delayedStarted reaches the TUI, user triggers a TUI translation.
				updated, _ = model.Update(core.EnterInputModeMsg{})
				model = updated.(tui.Model)
				updated, _ = model.Update(tea.PasteMsg{Content: "tui-new"})
				model = updated.(tui.Model)
				updated, tuiCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				model = updated.(tui.Model)
				if tuiCmd == nil {
					t.Fatal("TUI submit must return translation cmd")
				}

				// 3. TUI cmd runs in Service (Seq=2), superseding IPC (Seq=1).
				tuiMsg := tuiCmd()
				resMsg, ok := tuiMsg.(core.TranslationResultMsg)
				if !ok || resMsg.Seq != 2 || resMsg.Translation != "tui-win" {
					t.Fatalf("tuiCmd returned %#v, want TranslationResultMsg{Seq:2, Translation:tui-win}", tuiMsg)
				}

				// IPC handler must finish with ErrSuperseded and emit no outcome to ipcCh.
				select {
				case resp := <-ipcRespCh:
					if resp.OK || !strings.Contains(resp.Error, core.ErrSuperseded.Error()) {
						t.Fatalf("superseded IPC resp = %+v, want ErrSuperseded", resp)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("timed out waiting for superseded IPC handler to finish")
				}
				select {
				case extra := <-ipcCh:
					t.Fatalf("superseded IPC emitted unexpected msg: %#v", extra)
				default:
				}

				// 4. Deliver delayedStarted and resMsg in the order under test.
				if startedBeforeResult {
					updated, _ = model.Update(delayedStarted)
					model = updated.(tui.Model)
					updated, _ = model.Update(resMsg)
					model = updated.(tui.Model)
				} else {
					updated, _ = model.Update(resMsg)
					model = updated.(tui.Model)
					updated, _ = model.Update(delayedStarted)
					model = updated.(tui.Model)
				}

				if model.Loading {
					t.Fatal("model.Loading stuck true after TUI superseded IPC")
				}
				if model.Error != "" {
					t.Fatalf("unexpected model.Error = %q", model.Error)
				}
				if len(model.Records) != 1 || model.Records[0].Translation != "tui-win" {
					t.Fatalf("records = %+v, want single tui-win record", model.Records)
				}
			})
		}
	})

	t.Run("IPC supersedes TUI without losing result or freezing Loading", func(t *testing.T) {
		tuiStarted := make(chan struct{}, 1)
		svc := core.NewService(funcTranslator(func(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
			if req.Text == "tui-old" {
				select {
				case tuiStarted <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return translator.TranslationResult{}, ctx.Err()
			}
			return translator.TranslationResult{
				Translation: "ipc-win",
				Provider:    "fake",
				Model:       "m",
			}, nil
		}))

		cfg := config.DefaultConfig()
		ipcCh := make(chan tea.Msg, 8)
		handler := newIPCHandler(cfg, svc, ipcCh)

		model := newTUIModel(context.Background(), svc, "tui-old", false, false, cfg)
		updated, schedCmd := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		model = updated.(tui.Model)
		updated, tuiCmd := model.Update(schedCmd())
		model = updated.(tui.Model)

		tuiMsgCh := make(chan tea.Msg, 1)
		go func() {
			tuiMsgCh <- tuiCmd()
		}()

		select {
		case <-tuiStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for TUI translation to start")
		}

		// IPC supersedes TUI (Seq=2).
		resp := handler(context.Background(), ipc.Request{
			Version:    ipc.ProtocolVersion,
			Type:       ipc.TypeTranslate,
			RequestID:  "ipc-2",
			Text:       "ipc-new",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if !resp.OK || resp.Translation != "ipc-win" {
			t.Fatalf("IPC resp = %+v, want OK ipc-win", resp)
		}

		// TUI cmd must return TranslationSupersededMsg.
		select {
		case msg := <-tuiMsgCh:
			if _, ok := msg.(core.TranslationSupersededMsg); !ok {
				t.Fatalf("superseded TUI cmd returned %#v, want TranslationSupersededMsg", msg)
			}
			updated, _ = model.Update(msg)
			model = updated.(tui.Model)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for superseded TUI cmd")
		}
		if !model.Loading {
			t.Fatal("TranslationSupersededMsg must not clear Loading before IPC result arrives")
		}

		// Deliver IPC's Result BEFORE its Started to also verify out-of-order safety.
		ipcStartedMsg := (<-ipcCh).(core.TranslationStartedMsg)
		ipcResultMsg := (<-ipcCh).(core.TranslationResultMsg)
		if ipcStartedMsg.Seq != 2 || ipcResultMsg.Seq != 2 {
			t.Fatalf("IPC seqs = (%d, %d), want (2, 2)", ipcStartedMsg.Seq, ipcResultMsg.Seq)
		}

		updated, _ = model.Update(ipcResultMsg)
		model = updated.(tui.Model)
		updated, _ = model.Update(ipcStartedMsg)
		model = updated.(tui.Model)

		if model.Loading {
			t.Fatal("model.Loading stuck true when IPC Result overtook IPC Started")
		}
		if len(model.Records) != 1 || model.Records[0].Translation != "ipc-win" {
			t.Fatalf("records = %+v, want single ipc-win record", model.Records)
		}
	})
}
