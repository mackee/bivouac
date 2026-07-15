package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mackee/bivouac/internal/config"
	"github.com/mackee/bivouac/internal/mvm"
	"github.com/mackee/bivouac/internal/state"
)

// newTestApp builds an appContext that never talks to AWS: cfg is a minimal
// valid config, store is backed by a fresh state file under t.TempDir(), and
// svc wraps fake (via mvm.NewForTest) with a near-zero poll interval.
func newTestApp(t *testing.T, fake *fakeMicrovmsAPI) *appContext {
	t.Helper()

	statePath := filepath.Join(t.TempDir(), "state.json")
	store, err := state.Open(statePath)
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}

	return &appContext{
		cfg:   &config.Config{Region: "ap-northeast-1"},
		svc:   mvm.NewForTest(fake, time.Millisecond),
		store: store,
	}
}
