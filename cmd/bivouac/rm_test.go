package main

import (
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"

	"github.com/mackee/bivouac/internal/state"
)

// TestRmCmd_Terminates exercises the ordinary path: TerminateMicrovm
// succeeds, and rm removes the instance from local state.
func TestRmCmd_Terminates(t *testing.T) {
	fake := &fakeMicrovmsAPI{}
	app := newTestApp(t, fake)

	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-1",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	cmd := newRmCmd(app)
	out := captureStdout(t, func() {
		if err := cmd.RunE(cmd, []string{"dev"}); err != nil {
			t.Fatalf("rm: %v", err)
		}
	})

	if _, ok := app.store.Get("dev"); ok {
		t.Errorf("expected %q to be removed from local state", "dev")
	}
	if !strings.Contains(out, "Terminated") {
		t.Errorf("expected output to mention Terminated, got:\n%s", out)
	}
}

// TestRmCmd_AlreadyGoneStillRemovesLocalState covers the bug where
// TerminateMicrovm failing with ResourceNotFoundException (the MicroVM was
// terminated long enough ago that AWS purged its record) used to propagate
// as an error and leave the now-unreachable instance stuck in local state
// forever. rm should treat "already gone" as success and still clear it.
func TestRmCmd_AlreadyGoneStillRemovesLocalState(t *testing.T) {
	fake := &fakeMicrovmsAPI{terminateMicrovmErr: &types.ResourceNotFoundException{}}
	app := newTestApp(t, fake)

	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-1",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	cmd := newRmCmd(app)
	out := captureStdout(t, func() {
		if err := cmd.RunE(cmd, []string{"dev"}); err != nil {
			t.Fatalf("rm: expected not-found to be tolerated, got error: %v", err)
		}
	})

	if _, ok := app.store.Get("dev"); ok {
		t.Errorf("expected %q to be removed from local state even though AWS had already forgotten it", "dev")
	}
	if !strings.Contains(out, "already gone") {
		t.Errorf("expected output to note the instance was already gone, got:\n%s", out)
	}
}

// TestRmCmd_OtherTerminateErrorPropagates ensures only not-found is
// tolerated: any other TerminateMicrovm error (network, permissions,
// unexpected AWS-side failure) must still surface to the caller, and must
// leave the instance tracked locally so the user can retry.
func TestRmCmd_OtherTerminateErrorPropagates(t *testing.T) {
	fake := &fakeMicrovmsAPI{terminateMicrovmErr: &types.AccessDeniedException{}}
	app := newTestApp(t, fake)

	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-1",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	cmd := newRmCmd(app)
	err := cmd.RunE(cmd, []string{"dev"})
	if err == nil {
		t.Fatalf("expected rm to propagate a non-not-found TerminateMicrovm error")
	}

	if _, ok := app.store.Get("dev"); !ok {
		t.Errorf("expected %q to remain tracked locally after a failed terminate", "dev")
	}
}

// TestRmCmd_UnknownName ensures the pre-existing "not locally tracked"
// validation still works.
func TestRmCmd_UnknownName(t *testing.T) {
	app := newTestApp(t, &fakeMicrovmsAPI{})
	cmd := newRmCmd(app)

	err := cmd.RunE(cmd, []string{"ghost"})
	if err == nil {
		t.Fatalf("expected error for an untracked instance name")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Errorf("err = %v, want mention of the untracked name", err)
	}
}
