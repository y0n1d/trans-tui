package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/ipc"
	"github.com/y0n1d/trans-tui/internal/translator"
	"github.com/y0n1d/trans-tui/ui/tui"
)

type capturedLLMRequest struct {
	mu       sync.Mutex
	messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
}

func (c *capturedLLMRequest) set(msgs []struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = append([]struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}(nil), msgs...)
}

func (c *capturedLLMRequest) snapshot() (systemPrompt, userPrompt string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.messages {
		switch m.Role {
		case "system":
			systemPrompt = m.Content
		case "user":
			userPrompt = m.Content
		}
	}
	return systemPrompt, userPrompt
}

func startCaptureOpenAIServer(t *testing.T, reply string) (*httptest.Server, *capturedLLMRequest) {
	t.Helper()
	cap := &capturedLLMRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		cap.set(body.Messages)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

func startRealIPCServer(t *testing.T, cfg config.Config) (string, chan tea.Msg) {
	t.Helper()
	prov, err := newProvider(cfg)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	svc := newService(prov, cfg)
	ipcCh := make(chan tea.Msg, 16)
	socketPath := tempSocketPath(t)

	ctx, cancel := context.WithCancel(context.Background())
	srv := ipc.NewServer(socketPath, newIPCHandler(cfg, svc, ipcCh))
	if err := srv.Listen(ctx); err != nil {
		cancel()
		t.Fatalf("Listen: %v", err)
	}
	go func() { _ = srv.Serve(ctx) }()
	t.Cleanup(cancel)

	return socketPath, ipcCh
}

func TestIPCInlineDirectiveEnabledAndDisabled(t *testing.T) {
	llmSrv, cap := startCaptureOpenAIServer(t, "こんにちは")

	cfg := config.DefaultConfig()
	cfg.Provider.APIKeyEnv = ""
	cfg.Provider.Proxy = false
	cfg.Provider.OpenAI.BaseURL = llmSrv.URL
	cfg.Provider.OpenAI.Model = "test-llm"
	cfg.Translation.SourceLang = "auto"
	cfg.Translation.TargetLang = "auto"

	socketPath, ipcCh := startRealIPCServer(t, cfg)

	t.Run("AllowDirective true parses directive, cleans source, overrides target, passes instruction", func(t *testing.T) {
		resp, err := ipc.SendRequest(socketPath, ipc.Request{
			Version:        ipc.ProtocolVersion,
			Type:           ipc.TypeTranslate,
			RequestID:      "dir-on",
			Text:           "你好世界 | 日语 简写",
			SourceLang:     "auto",
			TargetLang:     "auto",
			AllowDirective: true,
		})
		if err != nil {
			t.Fatalf("SendRequest: %v", err)
		}
		if !resp.OK {
			t.Fatalf("resp not OK: %s", resp.Error)
		}
		if resp.Translation != "こんにちは" {
			t.Errorf("resp.Translation = %q, want %q", resp.Translation, "こんにちは")
		}
		if resp.TargetLang != "ja" {
			t.Errorf("resp.TargetLang = %q, want %q", resp.TargetLang, "ja")
		}
		if resp.Directive != "日语 简写" {
			t.Errorf("resp.Directive = %q, want %q", resp.Directive, "日语 简写")
		}
		if resp.DirectiveIgnored {
			t.Errorf("resp.DirectiveIgnored = true, want false")
		}
		if resp.DirectiveNotice != "" {
			t.Errorf("resp.DirectiveNotice = %q, want empty", resp.DirectiveNotice)
		}

		sysPrompt, userPrompt := cap.snapshot()
		if userPrompt != "你好世界" {
			t.Errorf("LLM user prompt = %q, want cleaned %q", userPrompt, "你好世界")
		}
		if !strings.Contains(sysPrompt, "Target language: ja") {
			t.Errorf("LLM system prompt = %q, want substring %q", sysPrompt, "Target language: ja")
		}
		if !strings.Contains(sysPrompt, "简写") {
			t.Errorf("LLM system prompt = %q, want instruction %q", sysPrompt, "简写")
		}

		if _, ok := (<-ipcCh).(core.TranslationStartedMsg); !ok {
			t.Fatal("expected TranslationStartedMsg first")
		}
		resMsg, ok := (<-ipcCh).(core.TranslationResultMsg)
		if !ok {
			t.Fatal("expected TranslationResultMsg second")
		}
		if resMsg.Source != "你好世界" {
			t.Errorf("TranslationResultMsg.Source = %q, want cleaned %q", resMsg.Source, "你好世界")
		}
		if resMsg.TargetLang != "ja" {
			t.Errorf("TranslationResultMsg.TargetLang = %q, want %q", resMsg.TargetLang, "ja")
		}
		if resMsg.Directive != "日语 简写" {
			t.Errorf("TranslationResultMsg.Directive = %q, want %q", resMsg.Directive, "日语 简写")
		}
		if resMsg.DirectiveIgnored || resMsg.DirectiveNotice != "" || resMsg.UsedFallback {
			t.Errorf("unexpected degradation flags: ignored=%v notice=%q fallback=%v",
				resMsg.DirectiveIgnored, resMsg.DirectiveNotice, resMsg.UsedFallback)
		}
	})

	t.Run("AllowDirective false preserves raw text containing pipe verbatim", func(t *testing.T) {
		raw := "cat a | grep b"
		resp, err := ipc.SendRequest(socketPath, ipc.Request{
			Version:        ipc.ProtocolVersion,
			Type:           ipc.TypeTranslate,
			RequestID:      "dir-off",
			Text:           raw,
			SourceLang:     "auto",
			TargetLang:     "auto",
			AllowDirective: false,
		})
		if err != nil {
			t.Fatalf("SendRequest: %v", err)
		}
		if !resp.OK {
			t.Fatalf("resp not OK: %s", resp.Error)
		}
		if resp.TargetLang != "zh" {
			t.Errorf("resp.TargetLang = %q, want %q", resp.TargetLang, "zh")
		}
		if resp.Directive != "" {
			t.Errorf("resp.Directive = %q, want empty", resp.Directive)
		}

		sysPrompt, userPrompt := cap.snapshot()
		if userPrompt != raw {
			t.Errorf("LLM user prompt = %q, want verbatim %q", userPrompt, raw)
		}
		if !strings.Contains(sysPrompt, "Translate to zh") {
			t.Errorf("LLM system prompt = %q, want %q", sysPrompt, "Translate to zh")
		}
		if strings.Contains(sysPrompt, "grep b") {
			t.Errorf("LLM system prompt unexpectedly contains pipe tail: %q", sysPrompt)
		}

		if _, ok := (<-ipcCh).(core.TranslationStartedMsg); !ok {
			t.Fatal("expected TranslationStartedMsg first")
		}
		resMsg, ok := (<-ipcCh).(core.TranslationResultMsg)
		if !ok {
			t.Fatal("expected TranslationResultMsg second")
		}
		if resMsg.Source != raw {
			t.Errorf("TranslationResultMsg.Source = %q, want verbatim %q", resMsg.Source, raw)
		}
		if resMsg.Directive != "" {
			t.Errorf("TranslationResultMsg.Directive = %q, want empty", resMsg.Directive)
		}
	})
}

func TestIPCHandlerErrorPreservesDirectiveFieldsForRetry(t *testing.T) {
	stub := &stubTranslator{err: errors.New("unauthorized")}
	svc := core.NewService(stub)
	ch := make(chan tea.Msg, 4)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	resp := handler(context.Background(), ipc.Request{
		Version:        ipc.ProtocolVersion,
		Type:           ipc.TypeTranslate,
		RequestID:      "err-dir",
		Text:           "你好 | 日语 简写",
		SourceLang:     "auto",
		TargetLang:     "auto",
		AllowDirective: true,
	})
	if resp.OK {
		t.Fatal("expected OK=false on provider error")
	}

	if _, ok := (<-ch).(core.TranslationStartedMsg); !ok {
		t.Fatal("expected TranslationStartedMsg first")
	}
	errMsg, ok := (<-ch).(core.TranslationErrorMsg)
	if !ok {
		t.Fatal("expected TranslationErrorMsg second")
	}
	if errMsg.Source != "你好" {
		t.Errorf("Source = %q, want cleaned %q", errMsg.Source, "你好")
	}
	if errMsg.TargetLang != "ja" {
		t.Errorf("TargetLang = %q, want %q", errMsg.TargetLang, "ja")
	}
	if errMsg.DefaultTargetLang != "en" {
		t.Errorf("DefaultTargetLang = %q, want %q", errMsg.DefaultTargetLang, "en")
	}
	if errMsg.Instruction != "简写" {
		t.Errorf("Instruction = %q, want %q", errMsg.Instruction, "简写")
	}
	if errMsg.Directive != "日语 简写" {
		t.Errorf("Directive = %q, want %q", errMsg.Directive, "日语 简写")
	}
}

func TestEndToEndOfflineFallbackIgnoresDirectiveAndRevertsTarget(t *testing.T) {
	// Closed server triggers an eligible network error on primary.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	scriptPath := writeCommandHelper(t, "")

	cfg := config.DefaultConfig()
	cfg.Provider.Type = "openai-compatible"
	cfg.Provider.APIKeyEnv = ""
	cfg.Provider.Proxy = false
	cfg.Provider.Timeout = 5
	cfg.Provider.OpenAI.BaseURL = closedURL
	cfg.Provider.OpenAI.Model = "cloud-llm"
	cfg.Provider.Fallback = config.FallbackProviderConfig{
		Type:    "command",
		Timeout: 10,
		Command: config.CommandConfig{
			Command: []string{scriptPath},
			Model:   "argos",
		},
	}
	cfg.Translation.SourceLang = "auto"
	cfg.Translation.TargetLang = "auto"

	socketPath, ipcCh := startRealIPCServer(t, cfg)

	resp, err := ipc.SendRequest(socketPath, ipc.Request{
		Version:        ipc.ProtocolVersion,
		Type:           ipc.TypeTranslate,
		RequestID:      "fallback-dir",
		Text:           "你好 | 日语 简写",
		SourceLang:     "auto",
		TargetLang:     "auto",
		AllowDirective: true,
	})
	if err != nil {
		t.Fatalf("SendRequest: %v", err)
	}
	if !resp.OK {
		t.Fatalf("resp not OK: %s", resp.Error)
	}
	if resp.Translation != "cmd[auto->en]:你好" {
		t.Errorf("resp.Translation = %q, want %q", resp.Translation, "cmd[auto->en]:你好")
	}
	if resp.TargetLang != "en" {
		t.Errorf("resp.TargetLang = %q, want reverted %q", resp.TargetLang, "en")
	}
	if resp.Directive != "日语 简写" {
		t.Errorf("resp.Directive = %q, want %q", resp.Directive, "日语 简写")
	}
	if !resp.DirectiveIgnored {
		t.Error("resp.DirectiveIgnored = false, want true")
	}
	if resp.DirectiveNotice == "" {
		t.Error("resp.DirectiveNotice is empty, want non-empty notice")
	}

	if _, ok := (<-ipcCh).(core.TranslationStartedMsg); !ok {
		t.Fatal("expected TranslationStartedMsg first")
	}
	resMsg, ok := (<-ipcCh).(core.TranslationResultMsg)
	if !ok {
		t.Fatal("expected TranslationResultMsg second")
	}
	if resMsg.Source != "你好" {
		t.Errorf("resMsg.Source = %q, want cleaned %q", resMsg.Source, "你好")
	}
	if resMsg.TargetLang != "en" {
		t.Errorf("resMsg.TargetLang = %q, want reverted %q", resMsg.TargetLang, "en")
	}
	if resMsg.Directive != "日语 简写" {
		t.Errorf("resMsg.Directive = %q, want %q", resMsg.Directive, "日语 简写")
	}
	if !resMsg.UsedFallback {
		t.Error("resMsg.UsedFallback = false, want true")
	}
	if !resMsg.DirectiveIgnored {
		t.Error("resMsg.DirectiveIgnored = false, want true")
	}
	if resMsg.DirectiveNotice == "" {
		t.Error("resMsg.DirectiveNotice is empty, want non-empty notice")
	}
	if !strings.Contains(resMsg.Model, "(fallback)") {
		t.Errorf("resMsg.Model = %q, want fallback label", resMsg.Model)
	}
}

func TestCustomMultiCharDelimiterWiredThroughConfigIPCAndTUI(t *testing.T) {
	llmSrv, cap := startCaptureOpenAIServer(t, "ok-ja")

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	tomlContent := fmt.Sprintf(`
[provider]
type = "openai-compatible"
api_key_env = ""
timeout = 10
proxy = false

[provider.openai]
base_url = %q
model = "test-llm"

[translation]
source_lang = "auto"
target_lang = "auto"
directive_delimiter = "||"
`, llmSrv.URL)
	if err := os.WriteFile(cfgPath, []byte(tomlContent), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Translation.DirectiveDelimiter != "||" {
		t.Fatalf("DirectiveDelimiter = %q, want %q", cfg.Translation.DirectiveDelimiter, "||")
	}

	t.Run("IPC handler uses custom delimiter from config", func(t *testing.T) {
		socketPath, ipcCh := startRealIPCServer(t, cfg)

		// Single pipe is NOT the delimiter when configured as "||".
		resp, err := ipc.SendRequest(socketPath, ipc.Request{
			Version:        ipc.ProtocolVersion,
			Type:           ipc.TypeTranslate,
			RequestID:      "single-pipe",
			Text:           "你好 | ja",
			SourceLang:     "auto",
			TargetLang:     "auto",
			AllowDirective: true,
		})
		if err != nil {
			t.Fatalf("SendRequest(single-pipe): %v", err)
		}
		if !resp.OK || resp.Directive != "" || resp.TargetLang != "en" {
			t.Errorf("single pipe unexpectedly parsed: resp=%+v", resp)
		}
		<-ipcCh
		<-ipcCh

		// Double pipe IS the delimiter.
		resp, err = ipc.SendRequest(socketPath, ipc.Request{
			Version:        ipc.ProtocolVersion,
			Type:           ipc.TypeTranslate,
			RequestID:      "double-pipe",
			Text:           "你好 || ja 简写",
			SourceLang:     "auto",
			TargetLang:     "auto",
			AllowDirective: true,
		})
		if err != nil {
			t.Fatalf("SendRequest(double-pipe): %v", err)
		}
		if !resp.OK {
			t.Fatalf("resp not OK: %s", resp.Error)
		}
		if resp.TargetLang != "ja" || resp.Directive != "ja 简写" {
			t.Errorf("resp = %+v, want TargetLang=ja Directive='ja 简写'", resp)
		}
		sysPrompt, userPrompt := cap.snapshot()
		if userPrompt != "你好" {
			t.Errorf("userPrompt = %q, want %q", userPrompt, "你好")
		}
		if !strings.Contains(sysPrompt, "Target language: ja") || !strings.Contains(sysPrompt, "简写") {
			t.Errorf("sysPrompt = %q, want ja + 简写", sysPrompt)
		}
		<-ipcCh
		resMsg := (<-ipcCh).(core.TranslationResultMsg)
		if resMsg.Source != "你好" || resMsg.Directive != "ja 简写" {
			t.Errorf("resMsg = %+v", resMsg)
		}
	})

	t.Run("TUI model wires custom delimiter and initialAllowDirective", func(t *testing.T) {
		stub := &stubTranslator{
			result: translator.TranslationResult{
				Translation: "こんにちは",
				Provider:    "openai-compatible",
				Model:       "test-llm",
			},
		}
		svc := newService(stub, cfg)

		// Initial AllowDirective=true parses "||" on startup.
		mAllow := newTUIModelWithOptions(context.Background(), svc, RunOptions{
			Text:           "你好 || ja",
			AllowDirective: true,
		}, cfg, nil)
		updated, cmd := mAllow.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		if cmd == nil {
			t.Fatal("expected initial translation scheduling cmd")
		}
		updated, cmd = updated.Update(cmd())
		if cmd == nil {
			t.Fatal("expected translation cmd")
		}
		msg := cmd()
		updated, _ = updated.Update(msg)
		if stub.got.Text != "你好" || stub.got.TargetLang != "ja" {
			t.Errorf("initial AllowDirective=true got req=%+v, want Text=你好 TargetLang=ja", stub.got)
		}
		resMsg, ok := msg.(core.TranslationResultMsg)
		if !ok || resMsg.Directive != "ja" {
			t.Errorf("initial msg = %#v, want TranslationResultMsg with Directive=ja", msg)
		}

		// Initial AllowDirective=false keeps verbatim text on startup, but interactive input mode still parses "||".
		mNoAllow := newTUIModelWithOptions(context.Background(), svc, RunOptions{
			Text:           "你好 || ja",
			AllowDirective: false,
		}, cfg, nil)
		updated, cmd = mNoAllow.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		updated, cmd = updated.Update(cmd())
		_ = cmd()
		if stub.got.Text != "你好 || ja" || stub.got.TargetLang != "en" {
			t.Errorf("initial AllowDirective=false got req=%+v, want verbatim Text='你好 || ja' TargetLang=en", stub.got)
		}

		// Open input mode via EnterInputModeMsg and type "你好 || ja" -> preview must detect custom "||" delimiter.
		updated, _ = updated.Update(core.EnterInputModeMsg{})
		updated, _ = updated.Update(tea.PasteMsg{Content: "你好 || ja"})
		view := updated.(tui.Model).View().Content
		if !strings.Contains(view, "Target: ja") {
			t.Errorf("expected live directive preview with custom '||' delimiter in status bar, got:\n%s", view)
		}
	})
}

func TestClientTargetOverrideAndDirectiveDelimiterFingerprint(t *testing.T) {
	t.Run("client -t/--target override passes fingerprint check and reaches server", func(t *testing.T) {
		llmSrv, cap := startCaptureOpenAIServer(t, "こんにちは")
		cfg := config.DefaultConfig()
		cfg.Provider.APIKeyEnv = ""
		cfg.Provider.Proxy = false
		cfg.Provider.OpenAI.BaseURL = llmSrv.URL
		cfg.Provider.OpenAI.Model = "test-llm"
		cfg.Translation.SourceLang = "auto"
		cfg.Translation.TargetLang = "auto"

		origFP := cfg.Fingerprint()
		socketPath, ipcCh := startRealIPCServer(t, cfg)

		var stdout bytes.Buffer
		err := clientExchangeWithOptions(&stdout, socketPath, RunOptions{
			Text:           "你好",
			TargetLang:     "ja",
			AllowDirective: true,
		}, cfg)
		if err != nil {
			t.Fatalf("clientExchangeWithOptions failed: %v", err)
		}
		if stdout.String() != "こんにちは\n" {
			t.Errorf("stdout = %q, want %q", stdout.String(), "こんにちは\n")
		}
		if cfg.Translation.TargetLang != "auto" || cfg.Fingerprint() != origFP {
			t.Errorf("config was mutated: TargetLang=%q fp changed=%v", cfg.Translation.TargetLang, cfg.Fingerprint() != origFP)
		}
		sysPrompt, userPrompt := cap.snapshot()
		if userPrompt != "你好" || !strings.Contains(sysPrompt, "Translate to ja") {
			t.Errorf("LLM got user=%q system=%q, want user='你好' and 'Translate to ja'", userPrompt, sysPrompt)
		}
		<-ipcCh
		resMsg := (<-ipcCh).(core.TranslationResultMsg)
		if resMsg.TargetLang != "ja" {
			t.Errorf("resMsg.TargetLang = %q, want %q", resMsg.TargetLang, "ja")
		}
	})

	t.Run("standalone TUI initial translation honors RunOptions.TargetLang without mutating cfg", func(t *testing.T) {
		stub := &stubTranslator{
			result: translator.TranslationResult{Translation: "こんにちは", Provider: "p", Model: "m"},
		}
		cfg := config.DefaultConfig()
		cfg.Translation.TargetLang = "auto"
		origFP := cfg.Fingerprint()

		svc := newService(stub, cfg)
		m := newTUIModelWithOptions(context.Background(), svc, RunOptions{
			Text:           "你好",
			TargetLang:     "ja",
			AllowDirective: false,
		}, cfg, nil)

		updated, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		updated, cmd = updated.Update(cmd())
		_ = cmd()
		if stub.got.TargetLang != "ja" {
			t.Errorf("standalone initial translation TargetLang = %q, want %q", stub.got.TargetLang, "ja")
		}
		if cfg.Translation.TargetLang != "auto" || cfg.Fingerprint() != origFP {
			t.Error("cfg must not be mutated by RunOptions.TargetLang")
		}
	})

	t.Run("directive_delimiter mismatch is rejected by clientExchange", func(t *testing.T) {
		serverCfg := config.DefaultConfig()
		serverCfg.Translation.DirectiveDelimiter = "|"

		clientCfg := config.DefaultConfig()
		clientCfg.Translation.DirectiveDelimiter = "||"

		socketPath, _ := startProductionIPCServer(t, serverCfg)

		var stdout bytes.Buffer
		err := clientExchangeWithOptions(&stdout, socketPath, RunOptions{
			Text:           "hello",
			AllowDirective: true,
		}, clientCfg)
		const wantErr = "existing server uses a different configuration.\nStop the running server or use matching configuration."
		if err == nil {
			t.Fatal("expected config mismatch error for differing directive_delimiter")
		}
		if err.Error() != wantErr {
			t.Errorf("error = %q, want %q", err.Error(), wantErr)
		}
		if stdout.Len() != 0 {
			t.Errorf("stdout = %q, want empty", stdout.String())
		}
	})

	t.Run("matching default vs explicit pipe delimiter attaches cleanly", func(t *testing.T) {
		serverCfg := config.DefaultConfig()
		serverCfg.Translation.DirectiveDelimiter = ""

		clientCfg := config.DefaultConfig()
		clientCfg.Translation.DirectiveDelimiter = "|"

		socketPath, _ := startProductionIPCServer(t, serverCfg)

		var stdout bytes.Buffer
		err := clientExchangeWithOptions(&stdout, socketPath, RunOptions{
			Text:           "hello",
			AllowDirective: true,
		}, clientCfg)
		if err != nil {
			t.Fatalf("clientExchangeWithOptions failed for equivalent default delimiter: %v", err)
		}
		if stdout.String() != "translated\n" {
			t.Errorf("stdout = %q, want %q", stdout.String(), "translated\n")
		}
	})
}
