package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// --- [tts] parsing & normalization ------------------------------------------

func TestLoadTTSDefaultsDisabled(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TTS.Command != nil {
		t.Errorf("omitted [tts] => tts.command = %#v, want nil", cfg.TTS.Command)
	}
}

func TestLoadTTSExplicitEmptyNormalizesToNil(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n\n[tts]\ncommand = []\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TTS.Command != nil {
		t.Errorf("explicit command = [] => tts.command = %#v, want nil", cfg.TTS.Command)
	}
}

func TestNormalizeTTSTildeExpansion(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	original := []string{
		"~",
		"~/",
		"~/.config/niri/scripts/speak-selected-silent.sh",
		"-",
		"/usr/bin/espeak-ng",
		"~otheruser/bin/speak",
		"~otheruser",
		"--arg=~/literal",
	}
	backing := append([]string(nil), original...)

	cfg := DefaultConfig()
	cfg.TTS.Command = backing
	cfg.Normalize()

	want := []string{
		fakeHome,
		fakeHome,
		filepath.Join(fakeHome, ".config/niri/scripts/speak-selected-silent.sh"),
		"-",
		"/usr/bin/espeak-ng",
		"~otheruser/bin/speak",
		"~otheruser",
		"--arg=~/literal",
	}
	if !reflect.DeepEqual(cfg.TTS.Command, want) {
		t.Errorf("normalized tts.command =\n  %#v\nwant:\n  %#v", cfg.TTS.Command, want)
	}

	// Normalize must clone the slice and never mutate the caller's backing array.
	if !reflect.DeepEqual(backing, original) {
		t.Errorf("Normalize mutated caller's backing slice:\n  got  = %#v\n  want = %#v", backing, original)
	}

	// Idempotent on second Normalize call.
	cfg.Normalize()
	if !reflect.DeepEqual(cfg.TTS.Command, want) {
		t.Errorf("second Normalize changed tts.command = %#v, want %#v", cfg.TTS.Command, want)
	}
}

func TestLoadTTSTildeExpansionFromTOML(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[tts]
command = ["~/.config/niri/scripts/speak-selected-silent.sh", "-", "~", "~otheruser/speak"]
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	want := []string{
		filepath.Join(fakeHome, ".config/niri/scripts/speak-selected-silent.sh"),
		"-",
		fakeHome,
		"~otheruser/speak",
	}
	if !reflect.DeepEqual(cfg.TTS.Command, want) {
		t.Errorf("loaded tts.command = %#v, want %#v", cfg.TTS.Command, want)
	}
}

// --- [tts] validation -------------------------------------------------------

func TestValidateTTSCommand(t *testing.T) {
	t.Run("nil command is valid", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.TTS.Command = nil
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() with nil tts.command = %v, want nil", err)
		}
	})

	t.Run("empty slice command is valid", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.TTS.Command = []string{}
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() with empty tts.command = %v, want nil", err)
		}
	})

	t.Run("valid executable with args is valid", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.TTS.Command = []string{"/usr/bin/say", "-"}
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() with valid tts.command = %v, want nil", err)
		}
	})

	invalidCases := []struct {
		name string
		cmd  []string
	}{
		{"empty string", []string{""}},
		{"spaces", []string{"   "}},
		{"tab with args", []string{"\t", "-"}},
	}
	for _, tc := range invalidCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.TTS.Command = tc.cmd
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() accepted tts.command = %#v, want error", tc.cmd)
			}
			if !strings.Contains(err.Error(), "tts.command[0]") {
				t.Errorf("error = %q, want it to mention tts.command[0]", err)
			}
		})
	}
}

func TestLoadRejectsBlankTTSCommandExecutable(t *testing.T) {
	_, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[tts]
command = ["   ", "-"]
`))
	if err == nil {
		t.Fatal("Load accepted blank tts.command[0]")
	}
	if !strings.Contains(err.Error(), "tts.command[0]") {
		t.Errorf("error = %q, want it to mention tts.command[0]", err)
	}
}

// --- speak_record keybinding ------------------------------------------------

func TestSpeakRecordKeyBinding(t *testing.T) {
	t.Run("default keys", func(t *testing.T) {
		kb := DefaultKeyBindings()
		want := []string{".", "。"}
		if !reflect.DeepEqual(kb.SpeakRecord, want) {
			t.Errorf("default speak_record = %#v, want %#v", kb.SpeakRecord, want)
		}
	})

	t.Run("override via TOML", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[keybindings]
speak_record = ["s", "S"]
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []string{"s", "S"}
		if !reflect.DeepEqual(cfg.KeyBindings.SpeakRecord, want) {
			t.Errorf("speak_record = %#v, want %#v", cfg.KeyBindings.SpeakRecord, want)
		}
		if !reflect.DeepEqual(cfg.ResolveKeyBindings().SpeakRecord, want) {
			t.Errorf("resolved speak_record = %#v, want %#v", cfg.ResolveKeyBindings().SpeakRecord, want)
		}
	})

	t.Run("ResolveKeyBindings falls back when empty", func(t *testing.T) {
		kb := ResolveKeyBindings(KeyBindingsConfig{})
		want := []string{".", "。"}
		if !reflect.DeepEqual(kb.SpeakRecord, want) {
			t.Errorf("resolved speak_record = %#v, want %#v", kb.SpeakRecord, want)
		}
	})

	t.Run("Load rejects empty speak_record", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[keybindings]
speak_record = []
`))
		if err == nil {
			t.Fatal("Load accepted empty speak_record")
		}
		if !strings.Contains(err.Error(), "keybindings.speak_record") {
			t.Errorf("error = %q, want it to mention keybindings.speak_record", err)
		}
	})

	t.Run("Load and Validate reject blank speak_record key", func(t *testing.T) {
		kb := DefaultKeyBindings()
		kb.SpeakRecord = []string{".", "  "}
		if err := kb.Validate(); err == nil || !strings.Contains(err.Error(), "keybindings.speak_record") {
			t.Errorf("Validate() = %v, want error mentioning keybindings.speak_record", err)
		}

		_, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[keybindings]
speak_record = ["\t"]
`))
		if err == nil || !strings.Contains(err.Error(), "keybindings.speak_record") {
			t.Errorf("Load() = %v, want error mentioning keybindings.speak_record", err)
		}
	})
}

// --- Fingerprint invariants for TTS & speak_record --------------------------

func TestFingerprintTTSInvariants(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	t.Run("omitted [tts] equals explicit command = []", func(t *testing.T) {
		omitted, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load(omitted): %v", err)
		}
		explicit, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n\n[tts]\ncommand = []\n"))
		if err != nil {
			t.Fatalf("Load(explicit): %v", err)
		}
		if omitted.Fingerprint() != explicit.Fingerprint() {
			t.Errorf("omitted [tts] and explicit command=[] differ:\n  omitted  = %s\n  explicit = %s",
				omitted.Fingerprint(), explicit.Fingerprint())
		}

		// Programmatic empty slice vs nil slice also hash identically.
		progEmpty := DefaultConfig()
		progEmpty.TTS.Command = []string{}
		if progEmpty.Fingerprint() != omitted.Fingerprint() {
			t.Error("programmatic empty []string{} differs from omitted [tts]")
		}
	})

	t.Run("different tts.command values produce different fingerprints", func(t *testing.T) {
		disabled, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load(disabled): %v", err)
		}
		cmdA, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[tts]\ncommand = [\"/usr/bin/a\", \"-\"]\n"))
		if err != nil {
			t.Fatalf("Load(cmdA): %v", err)
		}
		cmdB, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[tts]\ncommand = [\"/usr/bin/b\", \"-\"]\n"))
		if err != nil {
			t.Fatalf("Load(cmdB): %v", err)
		}
		cmdAExtraArg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[tts]\ncommand = [\"/usr/bin/a\", \"--fast\", \"-\"]\n"))
		if err != nil {
			t.Fatalf("Load(cmdAExtraArg): %v", err)
		}

		fps := map[string]string{
			"disabled":     disabled.Fingerprint(),
			"cmdA":         cmdA.Fingerprint(),
			"cmdB":         cmdB.Fingerprint(),
			"cmdAExtraArg": cmdAExtraArg.Fingerprint(),
		}
		seen := map[string]string{}
		for name, fp := range fps {
			if other, dup := seen[fp]; dup {
				t.Errorf("%s and %s share fingerprint %s", name, other, fp)
			}
			seen[fp] = name
		}
	})

	t.Run("tilde path and expanded absolute path hash identically", func(t *testing.T) {
		absPath := filepath.Join(fakeHome, ".config/niri/scripts/speak-selected-silent.sh")
		tildeCfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[tts]\ncommand = [\"~/.config/niri/scripts/speak-selected-silent.sh\", \"-\"]\n"))
		if err != nil {
			t.Fatalf("Load(tilde): %v", err)
		}
		absCfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[tts]\ncommand = [\""+absPath+"\", \"-\"]\n"))
		if err != nil {
			t.Fatalf("Load(abs): %v", err)
		}
		if tildeCfg.Fingerprint() != absCfg.Fingerprint() {
			t.Errorf("tilde and absolute paths differ:\n  tilde = %s\n  abs   = %s",
				tildeCfg.Fingerprint(), absCfg.Fingerprint())
		}

		// Programmatic un-normalized config must hash identically AND remain unmutated.
		raw := DefaultConfig()
		raw.TTS.Command = []string{"~/.config/niri/scripts/speak-selected-silent.sh", "-"}
		if raw.Fingerprint() != absCfg.Fingerprint() {
			t.Error("un-normalized programmatic tilde config hashes differently from expanded path")
		}
		if raw.TTS.Command[0] != "~/.config/niri/scripts/speak-selected-silent.sh" {
			t.Errorf("Fingerprint mutated raw.TTS.Command[0] to %q", raw.TTS.Command[0])
		}
	})

	t.Run("different speak_record produces different fingerprint", func(t *testing.T) {
		a, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load(a): %v", err)
		}
		b, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[keybindings]\nspeak_record = [\"p\"]\n"))
		if err != nil {
			t.Fatalf("Load(b): %v", err)
		}
		if a.Fingerprint() == b.Fingerprint() {
			t.Error("changing keybindings.speak_record did not change the fingerprint")
		}
	})
}
