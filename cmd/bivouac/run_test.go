package main

import (
	"strings"
	"testing"
	"time"

	"github.com/mackee/bivouac/internal/state"
)

// TestRunCmd_NameRequired exercises the "--name is required" validation that
// lives directly in newRunCmd's RunE closure (before runRun is ever called),
// so it never needs a working fake beyond the zero-value one.
func TestRunCmd_NameRequired(t *testing.T) {
	app := newTestApp(t, &fakeMicrovmsAPI{})
	cmd := newRunCmd(app)

	err := cmd.RunE(cmd, []string{"my-image"})
	if err == nil {
		t.Fatalf("expected error when --name is not set")
	}
	if !strings.Contains(err.Error(), "--name is required") {
		t.Errorf("err = %v, want mention of --name required", err)
	}
}

// TestRunCmd_NameAlreadyTracked exercises the "already tracked locally"
// validation in newRunCmd's RunE closure.
func TestRunCmd_NameAlreadyTracked(t *testing.T) {
	app := newTestApp(t, &fakeMicrovmsAPI{})
	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-existing",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	cmd := newRunCmd(app)
	if err := cmd.Flags().Set("name", "dev"); err != nil {
		t.Fatalf("set --name: %v", err)
	}

	err := cmd.RunE(cmd, []string{"my-image"})
	if err == nil {
		t.Fatalf("expected error when --name is already tracked locally")
	}
	if !strings.Contains(err.Error(), `"dev"`) || !strings.Contains(err.Error(), "already tracked") {
		t.Errorf("err = %v, want mention of dev already being tracked", err)
	}
}
