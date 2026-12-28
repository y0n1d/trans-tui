package core

// TranslationResultMsg is a message for a successful translation.
type TranslationResultMsg struct {
	Seq              uint64
	RequestID        string
	Source           string
	Translation      string
	SourceLang       string
	TargetLang       string
	Provider         string
	Model            string
	Directive        string
	DirectiveIgnored bool
	DirectiveNotice  string
	UsedFallback     bool
}

// TranslationErrorMsg is a message for a failed translation.
type TranslationErrorMsg struct {
	Seq               uint64
	RequestID         string
	Source            string
	Error             string
	SourceLang        string
	TargetLang        string
	Directive         string
	DefaultTargetLang string
	Instruction       string
}

// TranslationSupersededMsg reports that a translation was abandoned because a
// newer one replaced it. It is deliberately distinct from
// TranslationErrorMsg: it must not clear Loading (the newer request still
// owns it), must not populate the error panel, and must not become the retry
// target. Handlers treat it as a no-op.
type TranslationSupersededMsg struct {
	Seq       uint64
	RequestID string
}

// TranslationStartedMsg signals that a translation has begun. It is emitted
// only for translations initiated outside the TUI model (the IPC handler), so
// the model can raise its existing Loading indicator at the same edge its own
// submit/retry/initial paths do. It is an in-process message and never
// travels on the IPC wire.
type TranslationStartedMsg struct {
	Seq       uint64
	RequestID string
}

// DisplayTextMsg signals the TUI to display text without translation.
type DisplayTextMsg struct {
	RequestID string
	Text      string
}

// InitialTranslationMsg signals the TUI to send its initial translation.
// The TUI schedules it from its first WindowSizeMsg — the point where layout
// (viewport) initialization is observably complete — so it never depends on
// startup timing.
type InitialTranslationMsg struct{}

// EnterInputModeMsg signals the TUI to open the input panel.
type EnterInputModeMsg struct{}
