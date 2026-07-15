package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeJsonnet(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestLoad_RegionRequired(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{ build_bucket: 'b' }`)

	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error when region is empty")
	}
	if !strings.Contains(err.Error(), "region is required") {
		t.Errorf("error = %v, want mention of region required", err)
	}
}

func TestLoad_RegionEmptyString(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{ region: '' }`)

	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error when region is an empty string")
	}
	if !strings.Contains(err.Error(), "region is required") {
		t.Errorf("error = %v, want mention of region required", err)
	}
}

func TestLoad_MustEnvUnset(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: std.native('must_env')('BIVOUAC_TEST_UNSET_VAR'),
	}`)

	os.Unsetenv("BIVOUAC_TEST_UNSET_VAR")
	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error when must_env references an unset variable")
	}
	if !strings.Contains(err.Error(), "evaluate jsonnet config") {
		t.Errorf("error = %v, want jsonnet evaluation error", err)
	}
}

func TestLoad_MustEnvSet(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: std.native('must_env')('BIVOUAC_TEST_REGION'),
	}`)

	t.Setenv("BIVOUAC_TEST_REGION", "ap-northeast-1")
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Region != "ap-northeast-1" {
		t.Errorf("Region = %q, want %q", cfg.Region, "ap-northeast-1")
	}
}

func TestLoad_EnvDefault(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: std.native('env')('BIVOUAC_TEST_REGION_ENV', 'us-west-2'),
	}`)

	os.Unsetenv("BIVOUAC_TEST_REGION_ENV")
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Region != "us-west-2" {
		t.Errorf("Region = %q, want default %q", cfg.Region, "us-west-2")
	}
}

func TestLoad_EnvSetOverridesDefault(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: std.native('env')('BIVOUAC_TEST_REGION_ENV2', 'us-west-2'),
	}`)

	t.Setenv("BIVOUAC_TEST_REGION_ENV2", "eu-west-1")
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Region != "eu-west-1" {
		t.Errorf("Region = %q, want %q", cfg.Region, "eu-west-1")
	}
}

func TestLoad_TfstateWithoutEnvVar(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: 'ap-northeast-1',
		build_bucket: std.native('tfstate')('output.build_bucket'),
	}`)

	os.Unsetenv("BIVOUAC_TFSTATE")
	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error when BIVOUAC_TFSTATE is unset and config calls tfstate()")
	}
	if !strings.Contains(err.Error(), "BIVOUAC_TFSTATE") {
		t.Errorf("error = %v, want mention of BIVOUAC_TFSTATE", err)
	}
}

// minimalTFStateV4 is a minimal Terraform state (format version 4) with a
// single output, enough for tfstate-lookup to resolve "output.build_bucket".
const minimalTFStateV4 = `{
  "version": 4,
  "terraform_version": "1.5.0",
  "serial": 1,
  "lineage": "00000000-0000-0000-0000-000000000000",
  "outputs": {
    "build_bucket": {
      "type": "string",
      "value": "my-bivouac-bucket"
    }
  },
  "resources": []
}`

func TestLoad_TfstateLookup(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "terraform.tfstate")
	if err := os.WriteFile(statePath, []byte(minimalTFStateV4), 0o644); err != nil {
		t.Fatalf("write tfstate: %v", err)
	}

	path := writeJsonnet(t, dir, "config.jsonnet", `{
		region: 'ap-northeast-1',
		build_bucket: std.native('tfstate')('output.build_bucket'),
	}`)

	t.Setenv("BIVOUAC_TFSTATE", statePath)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.BuildBucket != "my-bivouac-bucket" {
		t.Errorf("BuildBucket = %q, want %q", cfg.BuildBucket, "my-bivouac-bucket")
	}
}

func TestDefaultPath(t *testing.T) {
	t.Run("BIVOUAC_CONFIG_DIR takes priority", func(t *testing.T) {
		t.Setenv("BIVOUAC_CONFIG_DIR", "/tmp/bivouac-config-dir")
		got, err := DefaultPath()
		if err != nil {
			t.Fatalf("DefaultPath: %v", err)
		}
		want := filepath.Join("/tmp/bivouac-config-dir", "config.jsonnet")
		if got != want {
			t.Errorf("DefaultPath() = %q, want %q", got, want)
		}
	})

	t.Run("falls back to $HOME/.bivouac", func(t *testing.T) {
		os.Unsetenv("BIVOUAC_CONFIG_DIR")
		home := t.TempDir()
		t.Setenv("HOME", home)
		got, err := DefaultPath()
		if err != nil {
			t.Fatalf("DefaultPath: %v", err)
		}
		want := filepath.Join(home, ".bivouac", "config.jsonnet")
		if got != want {
			t.Errorf("DefaultPath() = %q, want %q", got, want)
		}
	})
}

func TestLoad_FileNotFound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "does-not-exist.jsonnet")

	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error for missing config file")
	}
	if !strings.Contains(err.Error(), "config file not found") {
		t.Errorf("error = %v, want mention of config file not found", err)
	}
}

func TestLoad_InvalidJsonnet(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `{ this is not valid jsonnet`)

	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error for invalid jsonnet")
	}
	if !strings.Contains(err.Error(), "evaluate jsonnet config") {
		t.Errorf("error = %v, want jsonnet evaluation error", err)
	}
}

func TestLoad_NonObjectResult(t *testing.T) {
	dir := t.TempDir()
	path := writeJsonnet(t, dir, "config.jsonnet", `[1, 2, 3]`)

	_, err := Load(context.Background(), path)
	if err == nil {
		t.Fatalf("expected error when jsonnet evaluates to a non-object")
	}
	if !strings.Contains(err.Error(), "did not evaluate to a JSON object") {
		t.Errorf("error = %v, want schema mismatch error", err)
	}
}
