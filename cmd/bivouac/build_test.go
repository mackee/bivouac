package main

import (
	"strings"
	"testing"

	"github.com/mackee/bivouac/internal/config"
)

// buildRunE runs newBuildCmd's RunE closure directly (not via Execute) with
// the given flags, against an appContext whose cfg is under the caller's
// control. Args are set to a harmless placeholder tag/dir so only the
// bucket/build-role-arn/base-image-arn validation is exercised.
func buildRunE(t *testing.T, cfg *config.Config, flags map[string]string) error {
	t.Helper()
	app := newTestApp(t, &fakeMicrovmsAPI{})
	app.cfg = cfg

	cmd := newBuildCmd(app)
	if err := cmd.Flags().Set("tag", "test-tag"); err != nil {
		t.Fatalf("set --tag: %v", err)
	}
	for name, val := range flags {
		if err := cmd.Flags().Set(name, val); err != nil {
			t.Fatalf("set --%s: %v", name, err)
		}
	}
	return cmd.RunE(cmd, nil)
}

func TestBuildCmd_TagRequired(t *testing.T) {
	app := newTestApp(t, &fakeMicrovmsAPI{})
	app.cfg = &config.Config{Region: "ap-northeast-1"}
	cmd := newBuildCmd(app)

	err := cmd.RunE(cmd, nil)
	if err == nil {
		t.Fatalf("expected error when --tag is not set")
	}
	if !strings.Contains(err.Error(), "--tag") {
		t.Errorf("err = %v, want mention of --tag", err)
	}
}

func TestBuildCmd_BucketMissing(t *testing.T) {
	cfg := &config.Config{
		Region:       "ap-northeast-1",
		BuildRoleArn: "arn:aws:iam::123456789012:role/build",
		BaseImageArn: "arn:aws:lambda:ap-northeast-1:aws:microvm-image:al2023-1",
	}
	err := buildRunE(t, cfg, nil)
	if err == nil {
		t.Fatalf("expected error when bucket is unset in both flag and config")
	}
	if !strings.Contains(err.Error(), "no S3 bucket configured") {
		t.Errorf("err = %v, want mention of missing bucket", err)
	}
}

func TestBuildCmd_BuildRoleArnMissing(t *testing.T) {
	cfg := &config.Config{
		Region:       "ap-northeast-1",
		BuildBucket:  "my-bucket",
		BaseImageArn: "arn:aws:lambda:ap-northeast-1:aws:microvm-image:al2023-1",
	}
	err := buildRunE(t, cfg, nil)
	if err == nil {
		t.Fatalf("expected error when build role is unset in both flag and config")
	}
	if !strings.Contains(err.Error(), "no build role configured") {
		t.Errorf("err = %v, want mention of missing build role", err)
	}
}

func TestBuildCmd_BaseImageArnMissing(t *testing.T) {
	cfg := &config.Config{
		Region:       "ap-northeast-1",
		BuildBucket:  "my-bucket",
		BuildRoleArn: "arn:aws:iam::123456789012:role/build",
	}
	err := buildRunE(t, cfg, nil)
	if err == nil {
		t.Fatalf("expected error when base image is unset in both flag and config")
	}
	if !strings.Contains(err.Error(), "no base image configured") {
		t.Errorf("err = %v, want mention of missing base image", err)
	}
}
