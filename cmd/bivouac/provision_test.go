package main

import (
	"os"
	"path/filepath"
	"testing"
)

// withWorkingDir temporarily chdirs into dir for the duration of the test,
// restoring the original working directory in cleanup. resolveConfigPath
// checks candidate paths relative to the current directory.
func withWorkingDir(t *testing.T, dir string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir(%s): %v", dir, err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(orig); err != nil {
			t.Fatalf("restore Chdir(%s): %v", orig, err)
		}
	})
}

func TestResolveConfigPath_ExplicitMissing(t *testing.T) {
	dir := t.TempDir()
	withWorkingDir(t, dir)

	_, found, err := resolveConfigPath(filepath.Join(dir, "does-not-exist.yaml"), []string{"aqua.yaml", "aqua.yml"})
	if err == nil {
		t.Fatalf("expected error for missing explicit path")
	}
	if found {
		t.Errorf("found = true, want false when explicit path is missing")
	}
}

func TestResolveConfigPath_ExplicitFound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "custom.yaml")
	if err := os.WriteFile(path, []byte("x: 1"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	got, found, err := resolveConfigPath(path, []string{"aqua.yaml", "aqua.yml"})
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	if !found {
		t.Errorf("found = false, want true")
	}
	if got != path {
		t.Errorf("path = %q, want %q", got, path)
	}
}

func TestResolveConfigPath_CandidatePriority(t *testing.T) {
	dir := t.TempDir()
	withWorkingDir(t, dir)

	// Both candidates exist; the first in the candidates slice should win.
	for _, name := range []string{"aqua.yaml", "aqua.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x: 1"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	got, found, err := resolveConfigPath("", []string{"aqua.yaml", "aqua.yml"})
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	if !found {
		t.Errorf("found = false, want true")
	}
	if got != "aqua.yaml" {
		t.Errorf("path = %q, want %q (first candidate should win)", got, "aqua.yaml")
	}
}

func TestResolveConfigPath_SecondCandidateWhenFirstMissing(t *testing.T) {
	dir := t.TempDir()
	withWorkingDir(t, dir)

	if err := os.WriteFile(filepath.Join(dir, "aqua.yml"), []byte("x: 1"), 0o644); err != nil {
		t.Fatalf("write aqua.yml: %v", err)
	}

	got, found, err := resolveConfigPath("", []string{"aqua.yaml", "aqua.yml"})
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	if !found {
		t.Errorf("found = false, want true")
	}
	if got != "aqua.yml" {
		t.Errorf("path = %q, want %q", got, "aqua.yml")
	}
}

func TestResolveConfigPath_NoneFound(t *testing.T) {
	dir := t.TempDir()
	withWorkingDir(t, dir)

	got, found, err := resolveConfigPath("", []string{"aqua.yaml", "aqua.yml"})
	if err != nil {
		t.Fatalf("resolveConfigPath: %v, want nil error when nothing is found", err)
	}
	if found {
		t.Errorf("found = true, want false")
	}
	if got != "" {
		t.Errorf("path = %q, want empty string", got)
	}
}
