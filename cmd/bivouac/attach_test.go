package main

import (
	"strings"
	"testing"
)

func TestBuildSessionEnvScript_Empty(t *testing.T) {
	if got := buildSessionEnvScript(nil); got != "" {
		t.Errorf("buildSessionEnvScript(nil) = %q, want empty string", got)
	}
	if got := buildSessionEnvScript(map[string]string{}); got != "" {
		t.Errorf("buildSessionEnvScript({}) = %q, want empty string", got)
	}
}

func TestBuildSessionEnvScript_SortedAndQuoted(t *testing.T) {
	got := buildSessionEnvScript(map[string]string{
		"PATH": "$HOME/.local/bin:$PATH",
		"FOO":  "bar",
	})
	want := " export FOO=\"bar\"\n export PATH=\"$HOME/.local/bin:$PATH\"\n"
	if got != want {
		t.Errorf("buildSessionEnvScript(...) = %q, want %q (FOO before PATH, sorted)", got, want)
	}
}

func TestBuildSessionEnvScript_EscapesDoubleQuotes(t *testing.T) {
	got := buildSessionEnvScript(map[string]string{"MSG": `say "hi"`})
	want := ` export MSG="say \"hi\""` + "\n"
	if got != want {
		t.Errorf("buildSessionEnvScript(...) = %q, want %q", got, want)
	}
}

func TestBuildSessionBootstrapScript_NoAttachShell(t *testing.T) {
	got := buildSessionBootstrapScript(nil, "")
	if strings.Contains(got, "exec ") {
		t.Errorf("script = %q, should not contain an exec line when attachShell is empty", got)
	}
	if !strings.HasSuffix(got, "clear\n") {
		t.Errorf("script = %q, should end with the clear command when there's no shell to exec", got)
	}
}

func TestBuildSessionBootstrapScript_WithAttachShell(t *testing.T) {
	got := buildSessionBootstrapScript(map[string]string{"FOO": "bar"}, "bash --login")
	want := procOneEnvironScript + ` export FOO="bar"` + "\nclear\nexec bash --login\n"
	if got != want {
		t.Errorf("script = %q, want %q", got, want)
	}
	// clear must come before exec, so leftover setup output is scrolled away
	// before the new shell process replaces this one.
	if strings.Index(got, "clear\n") > strings.Index(got, "exec ") {
		t.Errorf("script = %q, want clear before exec", got)
	}
}
