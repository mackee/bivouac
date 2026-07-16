package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"

	"github.com/mackee/bivouac/internal/state"
)

// captureStdout redirects os.Stdout for the duration of fn and returns
// whatever was written to it. lsInstances/lsImages write straight to
// os.Stdout via tabwriter, so this is the simplest way to capture their
// output without changing their signatures.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w

	fn()

	os.Stdout = old
	w.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("read captured stdout: %v", err)
	}
	return buf.String()
}

func TestLsInstances(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		getMicrovmOut: &lambdamicrovms.GetMicrovmOutput{State: types.MicrovmStateRunning},
	}
	app := newTestApp(t, fake)

	created := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	if err := app.store.Put(state.Instance{
		Name:            "dev",
		MicrovmId:       "mvm-1",
		ImageIdentifier: "my-image",
		CreatedAt:       created,
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	out := captureStdout(t, func() {
		if err := lsInstances(context.Background(), app); err != nil {
			t.Fatalf("lsInstances: %v", err)
		}
	})

	if !strings.Contains(out, "NAME") || !strings.Contains(out, "MICROVM ID") {
		t.Errorf("output missing header, got:\n%s", out)
	}
	if !strings.Contains(out, "dev") || !strings.Contains(out, "mvm-1") {
		t.Errorf("output missing instance row, got:\n%s", out)
	}
	if !strings.Contains(out, "RUNNING") {
		t.Errorf("output missing refreshed state RUNNING, got:\n%s", out)
	}
	if !strings.Contains(out, "2026-07-14") {
		t.Errorf("output missing created-at, got:\n%s", out)
	}
}

func TestLsInstances_UnknownStateOnError(t *testing.T) {
	fake := &fakeMicrovmsAPI{getMicrovmErr: context.DeadlineExceeded}
	app := newTestApp(t, fake)

	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-1",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	out := captureStdout(t, func() {
		if err := lsInstances(context.Background(), app); err != nil {
			t.Fatalf("lsInstances: %v", err)
		}
	})

	if !strings.Contains(out, "UNKNOWN") {
		t.Errorf("output should show UNKNOWN state when GetMicrovm fails, got:\n%s", out)
	}
}

func TestLsInstances_GoneStateOnNotFound(t *testing.T) {
	fake := &fakeMicrovmsAPI{getMicrovmErr: &types.ResourceNotFoundException{}}
	app := newTestApp(t, fake)

	if err := app.store.Put(state.Instance{
		Name:      "dev",
		MicrovmId: "mvm-1",
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	out := captureStdout(t, func() {
		if err := lsInstances(context.Background(), app); err != nil {
			t.Fatalf("lsInstances: %v", err)
		}
	})

	if !strings.Contains(out, "GONE") {
		t.Errorf("output should show GONE state when GetMicrovm returns ResourceNotFoundException, got:\n%s", out)
	}
	if strings.Contains(out, "UNKNOWN") {
		t.Errorf("output should not show UNKNOWN for a not-found error, got:\n%s", out)
	}
}

func TestLsImages(t *testing.T) {
	name := "my-image"
	latest := "3"
	createdAt := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	fake := &fakeMicrovmsAPI{
		listImagesOut: &lambdamicrovms.ListMicrovmImagesOutput{
			Items: []types.MicrovmImageSummary{
				{Name: &name, LatestActiveImageVersion: &latest, CreatedAt: &createdAt},
			},
		},
	}
	app := newTestApp(t, fake)

	out := captureStdout(t, func() {
		if err := lsImages(context.Background(), app); err != nil {
			t.Fatalf("lsImages: %v", err)
		}
	})

	if !strings.Contains(out, "NAME") || !strings.Contains(out, "LATEST ACTIVE VERSION") {
		t.Errorf("output missing header, got:\n%s", out)
	}
	if !strings.Contains(out, "my-image") || !strings.Contains(out, "3") {
		t.Errorf("output missing image row, got:\n%s", out)
	}
	if !strings.Contains(out, "2026-07-01") {
		t.Errorf("output missing created-at, got:\n%s", out)
	}
}

func TestLsImages_PropagatesError(t *testing.T) {
	fake := &fakeMicrovmsAPI{listImagesErr: context.DeadlineExceeded}
	app := newTestApp(t, fake)

	err := lsImages(context.Background(), app)
	if err == nil {
		t.Fatalf("expected lsImages to propagate ListImages error")
	}
}
