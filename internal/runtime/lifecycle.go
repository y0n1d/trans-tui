package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/ipc"
	"github.com/y0n1d/trans-tui/internal/translator"
	"github.com/y0n1d/trans-tui/internal/tts"
	"github.com/y0n1d/trans-tui/ui/tui"
	"io"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

type providerSpec struct {
	Type           string
	APIKeyEnv      string
	Timeout        int
	Proxy          bool
	OpenAI         config.OpenAIConfig
	Google         config.GoogleConfig
	DeepL          config.DeepLConfig
	LibreTranslate config.LibreTranslateConfig
	Command        config.CommandConfig
}

// newProvider builds the translator for cfg.Provider.Type, optionally wrapped
// with a fallback translator when cfg.Provider.Fallback.Type is non-empty.
//
// Every default (api_key_env per type, base URLs, timeout) is already resolved
// by config.Normalize, so this function only reads fields — it never invents
// fallbacks. Duplicating them here is exactly how the OPENAI_API_KEY default
// used to leak into google/deepl configs.
func newProvider(cfg config.Config) (translator.Translator, error) {
	primary, err := newSingleProvider(providerSpec{
		Type:           cfg.Provider.Type,
		APIKeyEnv:      cfg.Provider.APIKeyEnv,
		Timeout:        cfg.Provider.Timeout,
		Proxy:          cfg.Provider.Proxy,
		OpenAI:         cfg.Provider.OpenAI,
		Google:         cfg.Provider.Google,
		DeepL:          cfg.Provider.DeepL,
		LibreTranslate: cfg.Provider.LibreTranslate,
		Command:        cfg.Provider.Command,
	}, cfg.Translation.SystemPrompt)
	if err != nil {
		return nil, err
	}

	if cfg.Provider.Fallback.Type == "" {
		return primary, nil
	}

	fallback, err := newSingleProvider(providerSpec{
		Type:           cfg.Provider.Fallback.Type,
		APIKeyEnv:      cfg.Provider.Fallback.APIKeyEnv,
		Timeout:        cfg.Provider.Fallback.Timeout,
		Proxy:          cfg.Provider.Fallback.Proxy,
		OpenAI:         cfg.Provider.Fallback.OpenAI,
		Google:         cfg.Provider.Fallback.Google,
		DeepL:          cfg.Provider.Fallback.DeepL,
		LibreTranslate: cfg.Provider.Fallback.LibreTranslate,
		Command:        cfg.Provider.Fallback.Command,
	}, cfg.Translation.SystemPrompt)
	if err != nil {
		return nil, fmt.Errorf("fallback provider: %w", err)
	}

	return translator.NewFallbackTranslator(primary, fallback), nil
}

func newSingleProvider(spec providerSpec, systemPrompt string) (translator.Translator, error) {
	switch spec.Type {
	case "openai-compatible":
		return translator.NewOpenAICompatibleProvider(translator.OpenAICompatibleConfig{
			BaseURL:    spec.OpenAI.BaseURL,
			Model:      spec.OpenAI.Model,
			APIKeyEnv:  spec.APIKeyEnv,
			TimeoutSec: spec.Timeout,
			Proxy:      spec.Proxy,
			// Only the OpenAI-compatible provider builds an LLM system
			// prompt; the structured and command providers ignore translation.system_prompt.
			SystemPrompt: systemPrompt,
		}), nil
	case "google":
		return translator.NewGoogleProvider(
			spec.Google.BaseURL,
			spec.APIKeyEnv,
			spec.Timeout,
			spec.Proxy,
		), nil
	case "deepl":
		return translator.NewDeepLProvider(
			spec.DeepL.BaseURL,
			spec.APIKeyEnv,
			spec.Timeout,
			spec.Proxy,
		), nil
	case "libretranslate":
		return translator.NewLibreTranslateProvider(
			spec.LibreTranslate.BaseURL,
			spec.LibreTranslate.APIKeyEnv,
			spec.Timeout,
			spec.Proxy,
		), nil
	case "command":
		return translator.NewCommandProvider(translator.CommandConfig{
			Command:    spec.Command.Command,
			Model:      spec.Command.Model,
			TimeoutSec: spec.Timeout,
		}), nil
	default:
		return nil, fmt.Errorf("unknown provider type: %s", spec.Type)
	}
}

func isAlive(socketPath string) bool {
	conn, err := (&net.Dialer{Timeout: 500 * time.Millisecond}).Dial("unix", socketPath)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// serverAcquireTimeout bounds how long a concurrent launch waits when another
// instance holds the socket flock while binding or shutting down.
const serverAcquireTimeout = 2 * time.Second

func generateID() string {
	b := make([]byte, 16)
	_, _ = io.ReadFull(rand.Reader, b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// IsRunning reports whether a trans-tui server is currently reachable on the
// socket implied by cfg. Launchers use this to decide whether to create a new
// foot window or send the request directly via the existing server.
func IsRunning(cfg config.Config) bool {
	return isAlive(cfg.SocketPath)
}

// RunOptions configures a single CLI invocation of the runtime.
type RunOptions struct {
	Text           string
	InputInitial   bool
	DisplayMode    bool
	TargetLang     string // optional per-invocation target language override; empty uses cfg.Translation.TargetLang
	AllowDirective bool   // whether initial CLI/IPC text may be parsed for inline directives
}

func effectiveTargetLang(override string, cfg config.Config) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	return cfg.Translation.TargetLang
}

func newService(prov translator.Translator, cfg config.Config) *core.Service {
	svc := core.NewService(prov)
	if cfg.Translation.DirectiveDelimiter != "" {
		svc.SetDirectiveDelimiter(cfg.Translation.DirectiveDelimiter)
	}
	return svc
}

func Run(text string, inputInitial, displayMode bool, cfg config.Config) {
	RunWithOptions(RunOptions{
		Text:         text,
		InputInitial: inputInitial,
		DisplayMode:  displayMode,
	}, cfg)
}

func RunWithOptions(opts RunOptions, cfg config.Config) {
	if err := runWithOptions(os.Stdout, opts, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(stdout io.Writer, text string, inputInitial, displayMode bool, cfg config.Config) error {
	return runWithOptions(stdout, RunOptions{
		Text:         text,
		InputInitial: inputInitial,
		DisplayMode:  displayMode,
	}, cfg)
}

func runWithOptions(stdout io.Writer, opts RunOptions, cfg config.Config) error {
	if isAlive(cfg.SocketPath) {
		return clientExchangeWithOptions(stdout, cfg.SocketPath, opts, cfg)
	}
	return runServerWithOptions(stdout, opts, cfg)
}

// clientExchange performs the whole client-side conversation with an already
// running server: the status probe, the config-fingerprint validation, and
// the follow-up request for the requested mode. Success output for translate
// mode is written to stdout; every failure is returned as an error instead of
// exiting, so tests cover this production code directly.
func clientExchange(stdout io.Writer, socketPath, text string, inputInitial, displayMode bool, cfg config.Config) error {
	return clientExchangeWithOptions(stdout, socketPath, RunOptions{
		Text:         text,
		InputInitial: inputInitial,
		DisplayMode:  displayMode,
	}, cfg)
}

func clientExchangeWithOptions(stdout io.Writer, socketPath string, opts RunOptions, cfg config.Config) error {
	statusID := generateID()
	statusResp, err := ipc.SendRequest(socketPath, ipc.Request{
		Version:   ipc.ProtocolVersion,
		Type:      ipc.TypeStatus,
		RequestID: statusID,
	})
	if err != nil {
		return err
	}
	if !statusResp.OK {
		return errors.New(statusResp.Error)
	}
	serverFingerprint := statusResp.Translation
	validFingerprint := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !validFingerprint.MatchString(serverFingerprint) {
		return errors.New("existing server uses an incompatible version.\nStop the running server and restart.")
	}
	clientFingerprint := cfg.Fingerprint()
	if serverFingerprint != clientFingerprint {
		return errors.New("existing server uses a different configuration.\nStop the running server or use matching configuration.")
	}

	if opts.InputInitial {
		reqID := generateID()
		resp, err := ipc.SendRequest(socketPath, ipc.Request{
			Version:   ipc.ProtocolVersion,
			Type:      ipc.TypeEnterInputMode,
			RequestID: reqID,
		})
		if err != nil {
			return err
		}
		if !resp.OK {
			if resp.Error != "" {
				return errors.New(resp.Error)
			}
			return errors.New("server rejected enter_input_mode request")
		}
		return nil
	}

	if opts.DisplayMode {
		// Check if server supports display_text capability.
		hasCap := false
		for _, cap := range statusResp.Capabilities {
			if cap == ipc.CapDisplayText {
				hasCap = true
				break
			}
		}
		if !hasCap {
			return errors.New("existing server does not support --display mode.\nStop the running server and restart with the latest version.")
		}

		reqID := generateID()
		resp, err := ipc.SendRequest(socketPath, ipc.Request{
			Version:   ipc.ProtocolVersion,
			Type:      ipc.TypeDisplayText,
			RequestID: reqID,
			Text:      opts.Text,
		})
		if err != nil {
			return err
		}
		if !resp.OK {
			return errors.New(resp.Error)
		}
		return nil
	}

	reqID := generateID()
	resp, err := ipc.SendRequest(socketPath, ipc.Request{
		Version:        ipc.ProtocolVersion,
		Type:           ipc.TypeTranslate,
		RequestID:      reqID,
		Text:           opts.Text,
		SourceLang:     cfg.Translation.SourceLang,
		TargetLang:     effectiveTargetLang(opts.TargetLang, cfg),
		AllowDirective: opts.AllowDirective,
	})
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}
	fmt.Fprintf(stdout, "%s\n", resp.Translation)
	return nil
}

func sendIPCMsg(ctx context.Context, ipcCh chan<- tea.Msg, msg tea.Msg) bool {
	select {
	case <-ctx.Done():
		return false
	default:
	}
	select {
	case ipcCh <- msg:
		return true
	case <-ctx.Done():
		return false
	}
}

func newIPCHandler(cfg config.Config, svc *core.Service, ipcCh chan<- tea.Msg) func(context.Context, ipc.Request) ipc.Response {
	return func(ctx context.Context, req ipc.Request) ipc.Response {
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
			if !sendIPCMsg(ctx, ipcCh, core.EnterInputModeMsg{}) {
				return ipc.Response{
					Version:   ipc.ProtocolVersion,
					RequestID: req.RequestID,
					OK:        false,
					Error:     ctx.Err().Error(),
				}
			}
			return ipc.Response{
				Version:   ipc.ProtocolVersion,
				RequestID: req.RequestID,
				OK:        true,
			}
		}

		if req.Type == ipc.TypeDisplayText {
			if !sendIPCMsg(ctx, ipcCh, core.DisplayTextMsg{
				RequestID: req.RequestID,
				Text:      req.Text,
			}) {
				return ipc.Response{
					Version:   ipc.ProtocolVersion,
					RequestID: req.RequestID,
					OK:        false,
					Error:     ctx.Err().Error(),
				}
			}
			return ipc.Response{
				Version:   ipc.ProtocolVersion,
				RequestID: req.RequestID,
				OK:        true,
			}
		}

		if err := ctx.Err(); err != nil {
			return ipc.Response{
				Version:   ipc.ProtocolVersion,
				RequestID: req.RequestID,
				OK:        false,
				Error:     err.Error(),
			}
		}

		preparedReq, parsed := svc.PrepareRequest(req.Text, req.SourceLang, req.TargetLang, req.AllowDirective)

		// Tag both start and completion messages with Service's monotonic
		// sequence number so tui.Model enforces a single latest-wins order
		// across IPC and TUI requests without holding Service's mutex across
		// ipcCh sends.
		result, err := svc.TranslateWithHooks(ctx, preparedReq, core.TranslateHooks{
			OnStart: func(seq uint64) {
				sendIPCMsg(ctx, ipcCh, core.TranslationStartedMsg{
					Seq:       seq,
					RequestID: req.RequestID,
				})
			},
			OnFinish: func(seq uint64, result translator.TranslationResult, err error, current bool) {
				if !current {
					return
				}
				if err != nil {
					// A superseded request must not reach the TUI as an error:
					// the newer request owns Loading, the error panel and
					// LastFailed. Only the still-waiting client of this
					// (cancelled) request learns what happened to it.
					if errors.Is(err, core.ErrSuperseded) {
						return
					}
					sendIPCMsg(ctx, ipcCh, core.TranslationErrorMsg{
						Seq:               seq,
						RequestID:         req.RequestID,
						Source:            preparedReq.Text,
						Error:             err.Error(),
						SourceLang:        preparedReq.SourceLang,
						TargetLang:        preparedReq.TargetLang,
						Directive:         parsed.RawDirective,
						DefaultTargetLang: preparedReq.DefaultTargetLang,
						Instruction:       preparedReq.Instruction,
					})
					return
				}
				sendIPCMsg(ctx, ipcCh, core.TranslationResultMsg{
					Seq:              seq,
					RequestID:        req.RequestID,
					Source:           preparedReq.Text,
					Translation:      result.Translation,
					SourceLang:       preparedReq.SourceLang,
					TargetLang:       result.TargetLang,
					Provider:         result.Provider,
					Model:            result.Model,
					Directive:        parsed.RawDirective,
					DirectiveIgnored: result.DirectiveIgnored,
					DirectiveNotice:  result.DirectiveNotice,
					UsedFallback:     result.UsedFallback,
				})
			},
		})
		if err != nil {
			if errors.Is(err, core.ErrSuperseded) {
				return ipc.Response{
					Version:   ipc.ProtocolVersion,
					RequestID: req.RequestID,
					OK:        false,
					Error:     core.ErrSuperseded.Error(),
				}
			}
			return ipc.Response{
				Version:   ipc.ProtocolVersion,
				RequestID: req.RequestID,
				OK:        false,
				Error:     err.Error(),
			}
		}
		return ipc.Response{
			Version:          ipc.ProtocolVersion,
			RequestID:        req.RequestID,
			OK:               true,
			Translation:      result.Translation,
			Provider:         result.Provider,
			Model:            result.Model,
			TargetLang:       result.TargetLang,
			Directive:        parsed.RawDirective,
			DirectiveIgnored: result.DirectiveIgnored,
			DirectiveNotice:  result.DirectiveNotice,
		}
	}
}

// startIPCServer binds the IPC socket and starts serving in the background.
// The bind is synchronous, so a listen failure is returned to the caller
// before any TUI starts: the process must never keep running as if a server
// were reachable when no socket exists. Serve only returns once ctx is
// cancelled — the normal shutdown path — so a spontaneous return is reported
// instead of silently dropped.
func startIPCServer(ctx context.Context, socketPath string, handler ipc.Handler) error {
	_, err := startIPCServerWait(ctx, socketPath, handler)
	return err
}

func startIPCServerWait(ctx context.Context, socketPath string, handler ipc.Handler) (<-chan struct{}, error) {
	server := ipc.NewServer(socketPath, handler)
	if err := server.Listen(ctx); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "Error: IPC server stopped: %v\n", err)
		}
	}()
	return done, nil
}

// acquireIPCServer attempts to become the single IPC server for socketPath.
// If another instance already holds the socket flock (ErrServerAlreadyRunning),
// it briefly waits for either that server's socket to become connectable
// (becameServer=false, so the caller proceeds as a client) or the lock to be
// released (becameServer=true, if the previous owner was shutting down).
func acquireIPCServer(ctx context.Context, socketPath string, handler ipc.Handler, timeout time.Duration) (<-chan struct{}, bool, error) {
	if isAlive(socketPath) {
		return nil, false, nil
	}

	srvDone, err := startIPCServerWait(ctx, socketPath, handler)
	if err == nil {
		return srvDone, true, nil
	}
	if !errors.Is(err, ipc.ErrServerAlreadyRunning) {
		return nil, false, err
	}

	deadline := time.Now().Add(timeout)
	for {
		if isAlive(socketPath) {
			return nil, false, nil
		}
		srvDone, err = startIPCServerWait(ctx, socketPath, handler)
		if err == nil {
			return srvDone, true, nil
		}
		if !errors.Is(err, ipc.ErrServerAlreadyRunning) {
			return nil, false, err
		}
		if time.Now().After(deadline) {
			return nil, false, fmt.Errorf("%w (socket did not become ready within %v)", ipc.ErrServerAlreadyRunning, timeout)
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func newSpeaker(cfg config.Config) tui.Speaker {
	if len(cfg.TTS.Command) == 0 {
		return nil
	}
	return tts.NewCommandSpeaker(cfg.TTS.Command)
}

func newTUIModel(ctx context.Context, svc *core.Service, text string, inputInitial, displayMode bool, cfg config.Config) tui.Model {
	return newTUIModelWithSpeaker(ctx, svc, text, inputInitial, displayMode, cfg, newSpeaker(cfg))
}

func newTUIModelWithSpeaker(ctx context.Context, svc *core.Service, text string, inputInitial, displayMode bool, cfg config.Config, speaker tui.Speaker) tui.Model {
	return newTUIModelWithOptions(ctx, svc, RunOptions{
		Text:         text,
		InputInitial: inputInitial,
		DisplayMode:  displayMode,
	}, cfg, speaker)
}

func newTUIModelWithOptions(ctx context.Context, svc *core.Service, opts RunOptions, cfg config.Config, speaker tui.Speaker) tui.Model {
	km := tui.NewKeyMapFromBindings(cfg.ResolveKeyBindings())
	theme := tui.NewTheme(cfg.Appearance)

	return tui.New(
		core.AppState{},
		svc,
		opts.Text,
		cfg.Translation.SourceLang,
		effectiveTargetLang(opts.TargetLang, cfg),
		opts.InputInitial,
		opts.DisplayMode,
		km,
		theme,
	).
		WithNavigation(cfg.Navigation).
		WithContext(ctx).
		WithSpeaker(speaker).
		WithDirectiveDelimiter(cfg.Translation.DirectiveDelimiter).
		WithInitialAllowDirective(opts.AllowDirective)
}

// runTUIWithShutdown runs the Bubble Tea program while pumping IPC messages
// and forwarding context cancellation to p.Quit(). It synchronously stops any
// active TTS speaker before returning on every exit path (normal quit, signal
// cancellation, or program error).
func runTUIWithShutdown(ctx context.Context, ipcCh <-chan tea.Msg, speaker tui.Speaker, p *tea.Program) error {
	if speaker != nil {
		defer func() { _ = speaker.Stop() }()
	}

	pumpDone := make(chan struct{})
	defer close(pumpDone)

	go func() {
		for {
			select {
			case msg := <-ipcCh:
				p.Send(msg)
			case <-pumpDone:
				return
			}
		}
	}()

	// One shutdown path for every signal in the NotifyContext set: ctx
	// cancellation triggers IPC server cleanup (unlinking the socket while
	// holding the flock) and ends p.Run. With bubbletea's signal handler
	// disabled a signal is the only thing that takes this path, so p.Quit()
	// cannot race another sender.
	go func() {
		select {
		case <-ctx.Done():
			p.Quit()
		case <-pumpDone:
		}
	}()

	// The initial translation is not sent from here anymore: the TUI schedules
	// it itself from its first WindowSizeMsg, i.e. once the viewport exists
	// (ui/tui scheduleInitialTranslation). A goroutine with a fixed delay only
	// guessed that condition and raced Program.Send against the program's own
	// initial resize message.

	if _, err := p.Run(); err != nil {
		return err
	}
	return nil
}

func runServer(stdout io.Writer, text string, inputInitial, displayMode bool, cfg config.Config) error {
	return runServerWithOptions(stdout, RunOptions{
		Text:         text,
		InputInitial: inputInitial,
		DisplayMode:  displayMode,
	}, cfg)
}

func runServerWithOptions(stdout io.Writer, opts RunOptions, cfg config.Config) error {
	prov, err := newProvider(cfg)
	if err != nil {
		return err
	}
	svc := newService(prov, cfg)

	ipcCh := make(chan tea.Msg, 10)

	handler := newIPCHandler(cfg, svc, ipcCh)

	// SIGINT, SIGTERM and SIGHUP all mean "shut down", and this context is
	// the single owner of that decision: it tears down the IPC server and
	// releases the socket/lock. SIGHUP is in the set because the process
	// outlives its terminal in normal use (launched from a compositor
	// keybinding), so a hangup must not kill it without removing the socket —
	// a stale socket path makes every later launch see a zombie server.
	//
	// Bubble Tea's own signal handler is disabled below (WithoutSignalHandler)
	// precisely so this is the only one. Two handlers racing is a deadlock,
	// not redundant safety: bubbletea sends its QuitMsg with an unguarded
	// `p.msgs <- QuitMsg{}` on an unbuffered channel, so if our p.Quit() wins
	// the single receive, that goroutine blocks forever and p.Run's shutdown
	// waits on it forever too — the terminal is never restored and the
	// process hangs. One owner, no race.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()

	srvDone, becameServer, err := acquireIPCServer(ctx, cfg.SocketPath, handler, serverAcquireTimeout)
	if err != nil {
		// Fail before the TUI starts: without a listening socket the TUI
		// would run while launchers and second invocations see no server.
		return fmt.Errorf("IPC server: %w", err)
	}
	if !becameServer {
		// Another instance won the startup race and is now accepting requests.
		cancel()
		return clientExchangeWithOptions(stdout, cfg.SocketPath, opts, cfg)
	}
	defer func() {
		cancel()
		<-srvDone
	}()

	speaker := newSpeaker(cfg)
	if speaker != nil {
		// Cancel the shared runtime context before the final Stop() so no
		// late tea.Cmd goroutine can spawn a new TTS subprocess after shutdown.
		defer func() {
			cancel()
			_ = speaker.Stop()
		}()
	}
	tuiModel := newTUIModelWithOptions(ctx, svc, opts, cfg, speaker)

	// WithoutSignalHandler: signals are handled by the NotifyContext above,
	// which owns cleanup and quits the program. Leaving bubbletea's handler
	// enabled would race two senders onto its unbuffered message channel and
	// can deadlock shutdown (see the comment on the NotifyContext).
	p := tea.NewProgram(tuiModel, tea.WithoutSignalHandler())

	return runTUIWithShutdown(ctx, ipcCh, speaker, p)
}
