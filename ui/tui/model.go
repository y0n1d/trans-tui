package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
)

var tuiRequestSeq atomic.Uint64

func nextRequestID() string {
	return fmt.Sprintf("tui-%d", tuiRequestSeq.Add(1))
}

type InitialTranslationMsg = core.InitialTranslationMsg
type EnterInputModeMsg = core.EnterInputModeMsg

type navigationConfig struct {
	followViewport bool
	set            bool
}

type Model struct {
	core.AppState
	viewport       viewport.Model
	ready          bool
	service        *core.Service
	lastText       string
	sourceLang     string
	targetLang     string
	terminalWidth  int
	terminalHeight int
	sel            selection
	semLines       []semanticLine
	semRows        []semanticRow
	// semRecordLineStart maps a record index to the index of its first
	// semantic line, so rendering can address a body line by position in
	// constant time instead of scanning semLines per record per frame.
	semRecordLineStart []int
	clipboard          clipboardWrite
	inputMode          bool
	textArea           textarea.Model
	inputSelecting     bool
	inputInitial       bool
	displayMode        bool
	keyMap             KeyMap
	theme              Theme
	nav                navigationConfig
	selectedRecord     int
	scrollDetached     bool
	clickRecord        int
	clickPressed       bool
	copyNoticeVisible  bool
	copyNoticeID       int
	ctx                context.Context
	activeSeq          uint64
	speaker            Speaker
	ttsSpeaking        bool
	ttsText            string
	ttsSeq             uint64
	ttsCancel          context.CancelFunc
	ttsNotice             string
	ttsNoticeID           int
	directiveDelimiter    string
	initialAllowDirective bool
	directiveNotice       string
	directiveNoticeID     int
}

// New builds the TUI model. theme comes from tui.NewTheme(config.Appearance)
// in the runtime; a zero Theme selects DefaultTheme() so tests and callers
// without appearance config keep the default look. km carries every
// configurable action; copy_selection is additionally pushed into the
// textarea's own keymap because the app intercepts that key.
func New(initial core.AppState, service *core.Service, text, sourceLang, targetLang string, inputInitial, displayMode bool, km KeyMap, theme Theme) Model {
	if !theme.set {
		theme = defaultTheme
	}
	ta := newInputTextArea(theme)
	if len(km.CopySelection.Keys()) > 0 {
		ta.KeyMap.CopySelection = km.CopySelection
	}

	delimiter := core.DefaultDirectiveDelimiter
	if service != nil && service.DirectiveDelimiter() != "" {
		delimiter = service.DirectiveDelimiter()
	}

	m := Model{
		AppState:           initial,
		service:            service,
		lastText:           text,
		sourceLang:         sourceLang,
		targetLang:         targetLang,
		clipboard:          osc52ClipboardWrite,
		textArea:           ta,
		inputInitial:       inputInitial,
		displayMode:        displayMode,
		keyMap:             km,
		theme:              theme,
		selectedRecord:     len(initial.Records) - 1,
		clickRecord:        -1,
		ctx:                context.Background(),
		directiveDelimiter: delimiter,
	}

	if inputInitial {
		m.inputMode = true
		// Must focus the textarea so textarea.Update() processes keys.
		// Without this, textarea.Update() returns early on every key.
		m.textArea.Focus()
	}

	return m
}

// WithContext configures the base context used for TUI-initiated translations
// (initial translation, manual input submit, and retry) so shutdown
// cancellation terminates in-flight requests cleanly. A nil ctx falls back to
// context.Background().
func (m Model) WithContext(ctx context.Context) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	m.ctx = ctx
	return m
}

func (m Model) translationContext() context.Context {
	if m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

// WithNavigation configures record navigation behavior on the Model.
func (m Model) WithNavigation(cfg config.NavigationConfig) Model {
	m.nav = navigationConfig{
		followViewport: cfg.FollowViewport,
		set:            true,
	}
	return m
}

// WithSpeaker configures the TTS speaker used by speak_record. A nil speaker
// leaves TTS disabled.
func (m Model) WithSpeaker(s Speaker) Model {
	m.speaker = s
	return m
}

// WithDirectiveDelimiter configures the delimiter used to parse inline
// translation directives in input mode and live preview. An empty delimiter is
// ignored so the model keeps its current delimiter.
func (m Model) WithDirectiveDelimiter(delim string) Model {
	if delim != "" {
		m.directiveDelimiter = delim
	}
	return m
}

// WithInitialAllowDirective controls whether the startup text passed to New
// may be parsed for inline directives. Defaults to false so piped stdin,
// Wayland selection, and OCR text stay verbatim while CLI positional arguments
// can opt in.
func (m Model) WithInitialAllowDirective(allow bool) Model {
	m.initialAllowDirective = allow
	return m
}

func (m Model) activeDirectiveDelimiter() string {
	if m.directiveDelimiter != "" {
		return m.directiveDelimiter
	}
	if m.service != nil && m.service.DirectiveDelimiter() != "" {
		return m.service.DirectiveDelimiter()
	}
	return core.DefaultDirectiveDelimiter
}

func (m Model) followViewport() bool {
	if !m.nav.set {
		return true
	}
	return m.nav.followViewport
}

func (m Model) activeRecordIndex() int {
	if len(m.Records) == 0 {
		return -1
	}
	if m.selectedRecord < 0 {
		return 0
	}
	if m.selectedRecord >= len(m.Records) {
		return len(m.Records) - 1
	}
	return m.selectedRecord
}

// newInputTextArea builds the single input component used by the TUI. Its
// width is replaced with the real panel content width on WindowSizeMsg. The
// configured prompt style is applied here so the prompt (and its continuation
// indent) renders with the theme's prompt color from the first frame.
func newInputTextArea(theme Theme) textarea.Model {
	ta := textarea.New()
	ta.Placeholder = "Type text to translate..."
	ta.ShowLineNumbers = false
	ta.SetVirtualCursor(false) // Use the real terminal cursor.
	// Disable Bubbles' built-in Ctrl+V paste binding: it deletes any active
	// selection and shells out via atotto/clipboard (which falls back to X11
	// xclip/xsel) to emit an unexported textarea.pasteMsg that Model.Update
	// does not forward. Terminal bracketed paste (Ctrl+Shift+V -> tea.PasteMsg
	// -> handleInputPaste) remains the single paste path.
	ta.KeyMap.Paste.SetEnabled(false)

	// DynamicHeight grows and shrinks with the textarea's own soft-wrapped
	// visual rows. MinHeight=1 keeps an empty input to one row.
	ta.DynamicHeight = true
	ta.MinHeight = 1
	// MaxHeight limits only the visible textarea viewport. Set an explicit,
	// effectively unbounded content limit so Bubbles does not apply its legacy
	// MaxHeight-as-logical-line-limit behavior when the visible viewport fills.
	ta.MaxContentHeight = math.MaxInt
	ta.SetHeight(1)

	// PromptInfo.LineNumber is the visual display-row index: textarea.View
	// increments it for every soft-wrapped segment. Reserve two cells for both
	// the first prompt and the continuation indentation before setting width.
	ta.SetPromptFunc(2, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			return "> "
		}
		return "  "
	})

	st := ta.Styles()
	st.Focused.Prompt = theme.InputPrompt
	st.Blurred.Prompt = theme.InputPrompt
	if bg := styleBackground(theme.InputPanel); bg != nil {
		applyBg := func(s *textarea.StyleState) {
			s.Base = s.Base.Background(bg)
			s.Text = s.Text.Background(bg)
			s.Placeholder = s.Placeholder.Background(bg)
			s.EndOfBuffer = s.EndOfBuffer.Background(bg)
			s.CursorLine = s.CursorLine.Background(bg)
			s.Prompt = s.Prompt.Background(bg)
		}
		applyBg(&st.Focused)
		applyBg(&st.Blurred)
	}
	ta.SetStyles(st)

	ta.SetWidth(60) // Safe fallback until the first WindowSizeMsg.
	return ta
}

// Init returns nil by design: Init runs before any message is handled, so at
// that point the viewport does not exist yet and the initial translation must
// not start. That trigger lives in the WindowSizeMsg handler
// (scheduleInitialTranslation), after layout initialization.
func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		firstLayout := !m.ready
		m = m.handleWindowSize(msg)
		// refreshHistory re-checks the viewport height after the textarea
		// resize may have changed it, then rebuilds the semantic map for the
		// new width and re-renders the history content.
		m = m.refreshHistory(false)
		if firstLayout {
			// The first WindowSizeMsg is the observable end of layout
			// initialization: handleWindowSize has just created the viewport
			// and set m.ready. Scheduling the initial translation from that
			// boundary — instead of a fixed startup delay in the runtime —
			// guarantees it is handled exactly once, after the viewport
			// exists, with no message-ordering race against this resize.
			return m, scheduleInitialTranslation
		}
		return m, nil

	case tea.KeyPressMsg:
		if m.inputMode {
			return m.handleInputKeyPress(msg)
		}
		return m.handleKeyPress(msg)

	case tea.PasteMsg:
		if m.inputMode {
			return m.handleInputPaste(msg)
		}
		return m, nil

	case tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseMotionMsg, tea.MouseWheelMsg:
		if m.inputMode {
			return m.handleInputMouse(msg)
		}
		return m.handleMouse(msg)

	case EnterInputModeMsg:
		return m.enterInputMode()

	case InitialTranslationMsg:
		return m.handleInitialTranslation()

	case core.TranslationStartedMsg:
		return m.handleTranslationStarted(msg)

	case core.TranslationResultMsg:
		return m.handleTranslationResult(msg)

	case core.TranslationSupersededMsg:
		return m.handleTranslationSuperseded()

	case core.TranslationErrorMsg:
		return m.handleTranslationError(msg)

	case core.DisplayTextMsg:
		return m.handleDisplayText(msg)

	case clipboardCopiedMsg:
		return m.handleClipboardCopied()

	case copyNoticeExpiredMsg:
		if msg.id == m.copyNoticeID {
			m.copyNoticeVisible = false
		}
		return m, nil

	case clipboardErrorMsg:
		return m.handleClipboardError(msg)

	case ttsFinishedMsg:
		return m.handleTTSFinished(msg)

	case ttsNoticeExpiredMsg:
		return m.handleTTSNoticeExpired(msg)

	case directiveNoticeExpiredMsg:
		return m.handleDirectiveNoticeExpired(msg)
	}

	return m, nil
}

func (m Model) View() tea.View {
	// surfaceView applies the full-surface background (or skips it when
	// transparent). Painting does not move the cursor: the coordinates
	// below are computed from the raw layout, which paintSurface preserves
	// cell-for-cell.
	v := tea.NewView(m.surfaceView())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion

	// Set real cursor position from textarea when in input mode.
	// textarea.Cursor() returns coordinates relative to the textarea viewport.
	// We add the absolute screen position of the textarea:
	//   Y = header + history viewport + input panel margin/border/padding
	//   X/Y = input panel margin + border + padding before its content
	// Note: textarea.Cursor() already includes prompt width, textarea
	// internal padding/border — we do NOT add those again.
	if m.inputMode {
		c := m.textArea.Cursor()
		if c != nil {
			v.Cursor = c
			x, y := m.inputTextAreaOrigin()
			v.Cursor.Position.X += x
			v.Cursor.Position.Y += y
		}
	}

	return v
}

// scheduleInitialTranslation makes the "layout initialized" boundary
// observable at the message layer: it is returned by the first WindowSizeMsg
// handler and emits InitialTranslationMsg, so the initial translation is
// always handled after the viewport exists. It replaces the fixed 200ms
// startup sleep that used to guess this condition from the clock.
func scheduleInitialTranslation() tea.Msg {
	return InitialTranslationMsg{}
}

func (m Model) handleInitialTranslation() (Model, tea.Cmd) {
	if m.lastText == "" {
		return m, nil
	}
	if m.displayMode {
		record := core.TranslationRecord{
			ID:         "display-initial",
			Source:     m.lastText,
			SourceLang: "OCR",
		}
		m.Records = append(m.Records, record)
		m.selectedRecord = len(m.Records) - 1
		m.scrollDetached = false
		return m.refreshHistory(true), nil
	}
	m.Loading = true
	m = m.recalcViewportHeight()
	req, parsed := m.prepareTranslationRequest(m.lastText, m.sourceLang, m.targetLang, m.initialAllowDirective)
	return m.startPreparedTranslation(req, parsed.RawDirective)
}

func newViewport(width, height int) viewport.Model {
	return viewport.New(
		viewport.WithWidth(width),
		viewport.WithHeight(height),
	)
}

func (m Model) staticHeight() int {
	h := m.fixedHeightWithoutInput()
	if m.inputMode {
		h += m.inputPanelHeight()
	}
	return h
}

// fixedHeightWithoutInput is the part of the layout that never depends on
// textarea.Height. Keeping it separate lets maxInputTextAreaHeight derive an
// input limit directly from terminal height without a height feedback loop.
func (m Model) fixedHeightWithoutInput() int {
	h := m.headerHeight() + m.statusBarHeight()
	if m.Loading {
		h++
	}
	if m.Error != "" {
		h += lipgloss.Height(m.renderErrorPanel(m.terminalWidth))
	}
	return h
}

func (m Model) statusBarHeight() int {
	if !m.themeOr().StatusBarEnabled {
		return 0
	}
	return 1
}

func (m Model) inputPanelHeight() int {
	if !m.inputMode {
		return 0
	}
	return m.textArea.Height() + m.themeOr().InputPanel.GetVerticalFrameSize()
}

const (
	minInputTextAreaHeight   = 1
	minHistoryViewportHeight = 1
)

// maxInputTextAreaHeight reserves one history row when the terminal has room
// for it. It deliberately depends only on terminal height, fixed UI, and the
// panel frame -- never on textarea.Height or the current history height.
func (m Model) maxInputTextAreaHeight() int {
	h := m.terminalHeight -
		m.fixedHeightWithoutInput() -
		m.themeOr().InputPanel.GetVerticalFrameSize() -
		minHistoryViewportHeight
	if h < minInputTextAreaHeight {
		return minInputTextAreaHeight
	}
	return h
}

// syncInputLayout applies the one-way input layout constraints. SetWidth
// triggers Bubbles' DynamicHeight recalculation after the new MaxHeight is in
// place, so textarea.Height is always its content height clamped to this cap.
func (m Model) syncInputLayout() Model {
	if !m.inputMode {
		return m
	}
	m.textArea.MaxHeight = m.maxInputTextAreaHeight()
	m.textArea.MaxContentHeight = math.MaxInt
	m.textArea.SetWidth(m.inputPanelContentWidth())
	return m
}

// inputPanelOuterWidth is the width passed to the input panel style's Width.
// Lip Gloss defines that width as the complete block width before margins,
// including the panel's border and padding.
func (m Model) inputPanelOuterWidth() int {
	w := m.terminalWidth - m.themeOr().InputPanel.GetHorizontalMargins()
	if w < 1 {
		return 1
	}
	return w
}

// inputPanelContentWidth returns the width available inside the input panel's
// border and padding. This is the exact width passed to textarea.SetWidth.
//
// Layout per row (left to right):
//
//	outer margin │ border/padding │ textarea total width │ border/padding │ outer margin
//
// terminal width = panel margins + panel block width
// panel block width = border/padding + textarea total width
// textareaTotalWidth = promptWidth(2) + textContentWidth
//
// textarea.SetWidth receives textareaTotalWidth; it subtracts promptWidth
// internally to get textContentWidth. We do NOT subtract prompt again.
func (m Model) inputPanelContentWidth() int {
	panel := m.themeOr().InputPanel
	w := m.inputPanelOuterWidth() -
		panel.GetHorizontalBorderSize() -
		panel.GetHorizontalPadding()
	if w < 1 {
		return 1
	}
	return w
}

// recalcViewportHeight keeps the total TUI height exactly equal to the
// terminal height whenever the error panel or loading indicator changes.
func (m Model) recalcViewportHeight() Model {
	if m.ready {
		m.viewport.SetHeight(m.historyViewportHeight())
	}
	return m
}

// refreshHistory is the single refresh path for the history panel. Every
// handler that changes history records or layout calls it, so exactly one
// authoritative semantic map exists: it is rebuilt here (never implicitly
// inside the renderer), the viewport height is recalculated, and the viewport
// content is re-rendered from that same map. scrollToBottom pins the view to
// the newest record; callers that only re-render without appending (resize,
// error changes) pass false so the existing scroll position is preserved.
func (m Model) refreshHistory(scrollToBottom bool) Model {
	m = m.recalcViewportHeight()
	m.buildSemanticMap(m.Records, m.historyContentWidth())
	m.viewport.SetContent(m.renderRecordsWithHighlight())
	if scrollToBottom {
		m.viewport.GotoBottom()
	}
	return m
}

// historyContentWidth is the one width used to both build the semantic map
// and render the history cards, so wrapped semantic rows and rendered rows
// can never disagree about where a line breaks.
func (m Model) historyContentWidth() int {
	if w := m.viewport.Width(); w > 0 {
		return w
	}
	return 80
}

func (m Model) historyViewportHeight() int {
	h := m.terminalHeight - m.staticHeight()
	if h < 0 {
		return 0
	}
	return h
}

func (m Model) headerHeight() int {
	if !m.themeOr().HeaderEnabled {
		return 0
	}
	return 1
}

// inputTextAreaOrigin is the terminal-cell location of textarea.View(). The
// textarea itself has no project-added frame; its origin is the content origin
// inside the input panel style. Cursor placement and mouse selection share
// this calculation so they cannot drift apart.
func (m Model) inputTextAreaOrigin() (x, y int) {
	panel := m.themeOr().InputPanel
	x = panel.GetMarginLeft() +
		panel.GetBorderLeftSize() +
		panel.GetPaddingLeft()
	y = m.headerHeight() + m.viewport.Height() +
		panel.GetMarginTop() +
		panel.GetBorderTopSize() +
		panel.GetPaddingTop()
	return x, y
}

func (m Model) inputTextAreaMousePosition(mouse tea.Mouse) (x, y int) {
	originX, originY := m.inputTextAreaOrigin()
	return mouse.X - originX, mouse.Y - originY
}

func (m Model) mouseInInputTextArea(mouse tea.Mouse) bool {
	x, y := m.inputTextAreaMousePosition(mouse)
	return x >= 0 && x < m.inputPanelContentWidth() &&
		y >= 0 && y < m.textArea.Height()
}

func (m Model) mouseInHistoryViewport(mouse tea.Mouse) bool {
	return mouse.X >= 0 && mouse.X < m.viewport.Width() &&
		mouse.Y >= m.headerHeight() &&
		mouse.Y < m.headerHeight()+m.viewport.Height()
}

func (m Model) prepareTranslationRequest(rawText, srcLang, tgtLang string, allowDirective bool) (translator.TranslationRequest, core.ParsedInput) {
	if m.service != nil && (m.directiveDelimiter == "" || m.directiveDelimiter == m.service.DirectiveDelimiter()) {
		return m.service.PrepareRequest(rawText, srcLang, tgtLang, allowDirective)
	}
	var parsed core.ParsedInput
	if allowDirective {
		parsed = core.ParseDirective(rawText, m.activeDirectiveDelimiter())
	} else {
		parsed = core.ParsedInput{Text: rawText}
	}
	defaultTarget := core.ResolveTargetLang(tgtLang, parsed.Text)
	req := translator.TranslationRequest{
		Text:              parsed.Text,
		SourceLang:        srcLang,
		TargetLang:        defaultTarget,
		DefaultTargetLang: defaultTarget,
		Instruction:       parsed.Instruction,
	}
	if parsed.TargetLang != "" {
		req.TargetLang = parsed.TargetLang
	}
	return req, parsed
}

func (m Model) startTranslation(text, srcLang, tgtLang string) (Model, tea.Cmd) {
	return m.startPreparedTranslation(translator.TranslationRequest{
		Text:       text,
		SourceLang: srcLang,
		TargetLang: tgtLang,
	}, "")
}

func (m Model) startPreparedTranslation(req translator.TranslationRequest, directive string) (Model, tea.Cmd) {
	return m, m.translatePreparedWithID(nextRequestID(), req, directive)
}

func (m Model) translateText(text, srcLang, tgtLang string) tea.Cmd {
	return m.translatePreparedWithID(nextRequestID(), translator.TranslationRequest{
		Text:       text,
		SourceLang: srcLang,
		TargetLang: tgtLang,
	}, "")
}

func (m Model) translatePreparedWithID(requestID string, req translator.TranslationRequest, directive string) tea.Cmd {
	ctx := m.translationContext()
	svc := m.service
	return func() tea.Msg {
		var (
			seq       uint64
			isCurrent bool
		)
		result, err := svc.TranslateWithHooks(ctx, req, core.TranslateHooks{
			OnStart: func(s uint64) {
				seq = s
			},
			OnFinish: func(s uint64, _ translator.TranslationResult, _ error, current bool) {
				seq = s
				isCurrent = current
			},
		})
		// Superseded means a newer translation took over (either via
		// ErrSuperseded cancellation or because a newer call entered Service
		// before this provider call returned). That request owns Loading and
		// the error panel now; surfacing this one would clear the spinner
		// while the real request is still running or append a stale record.
		if !isCurrent || errors.Is(err, core.ErrSuperseded) {
			return core.TranslationSupersededMsg{
				Seq:       seq,
				RequestID: requestID,
			}
		}
		if err != nil {
			return core.TranslationErrorMsg{
				Seq:               seq,
				RequestID:         requestID,
				Source:            req.Text,
				Error:             err.Error(),
				SourceLang:        req.SourceLang,
				TargetLang:        req.TargetLang,
				Directive:         directive,
				DefaultTargetLang: req.DefaultTargetLang,
				Instruction:       req.Instruction,
			}
		}
		return core.TranslationResultMsg{
			Seq:              seq,
			RequestID:        requestID,
			Source:           req.Text,
			Translation:      result.Translation,
			SourceLang:       req.SourceLang,
			TargetLang:       result.TargetLang,
			Provider:         result.Provider,
			Model:            result.Model,
			Directive:        directive,
			DirectiveIgnored: result.DirectiveIgnored,
			DirectiveNotice:  result.DirectiveNotice,
			UsedFallback:     result.UsedFallback,
		}
	}
}
