package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mackee/bivouac/internal/shellsession"
	"github.com/mackee/bivouac/internal/state"
)

// aquaConfigCandidates/miseConfigCandidates are the filenames bivouac looks
// for in the current directory when --aqua/--mise aren't given explicitly,
// in priority order.
var (
	aquaConfigCandidates = []string{"aqua.yaml", "aqua.yml"}
	miseConfigCandidates = []string{".mise.toml", "mise.toml", filepath.Join(".config", "mise", "config.toml")}
)

// remoteAquaConfigPath / remoteMiseConfigPath are where bivouac writes the
// pushed config inside the MicroVM. The mise path is mise's own default
// global config location, so `mise install` finds it with no extra
// configuration; aqua has no fixed default, so AQUA_CONFIG is set explicitly
// when running `aqua install`.
const (
	remoteAquaConfigPath = "$HOME/aqua.yaml"
	remoteAquaLockPath   = "$HOME/aqua-lock.yaml"
	remoteMiseConfigPath = "$HOME/.config/mise/config.toml"
)

// provisionTools pushes any aqua/mise config found locally into inst and
// runs `aqua install`/`mise install` there, streaming output live. It is a
// no-op (and never opens a shell session) if neither config is present, so
// `bivouac run` stays fast for images that don't use aqua/mise.
func provisionTools(ctx context.Context, app *appContext, inst state.Instance, aquaFlag, miseFlag string) error {
	aquaPath, hasAqua, err := resolveConfigPath(aquaFlag, aquaConfigCandidates)
	if err != nil {
		return err
	}
	misePath, hasMise, err := resolveConfigPath(miseFlag, miseConfigCandidates)
	if err != nil {
		return err
	}
	if !hasAqua && !hasMise {
		return nil
	}

	tokens, err := app.svc.CreateShellAuthToken(ctx, inst.MicrovmId, shellTokenExpirationMinutes)
	if err != nil {
		return err
	}
	token, ok := tokens[shellAuthTokenHeader]
	if !ok {
		return fmt.Errorf("shell auth token response did not include %q", shellAuthTokenHeader)
	}
	slog.Debug("created shell auth token",
		"microvm_id", inst.MicrovmId,
		"expiration_minutes", shellTokenExpirationMinutes,
		"token_present", token != "")

	sess, err := shellsession.Dial(ctx, inst.Endpoint, token)
	if err != nil {
		return err
	}
	defer sess.Close()

	if err := sendSessionBootstrap(ctx, sess, app.cfg.SessionEnv, app.cfg.AttachShell); err != nil {
		return err
	}

	if hasAqua {
		if err := installAqua(ctx, sess, aquaPath); err != nil {
			return err
		}
	}
	if hasMise {
		if err := installMise(ctx, sess, misePath); err != nil {
			return err
		}
	}
	return nil
}

func installAqua(ctx context.Context, sess *shellsession.Session, aquaPath string) error {
	fmt.Printf("Installing aqua tools from %s...\n", aquaPath)
	if err := pushFile(ctx, sess, aquaPath, remoteAquaConfigPath); err != nil {
		return fmt.Errorf("upload aqua config: %w", err)
	}

	lockPath := filepath.Join(filepath.Dir(aquaPath), "aqua-lock.yaml")
	if _, err := os.Stat(lockPath); err == nil {
		if err := pushFile(ctx, sess, lockPath, remoteAquaLockPath); err != nil {
			return fmt.Errorf("upload aqua lock file: %w", err)
		}
	}

	installCmd := fmt.Sprintf(`AQUA_CONFIG=%q aqua install`, remoteAquaConfigPath)
	code, err := sess.RunAndWait(ctx, installCmd, os.Stdout)
	slog.Debug("remote command finished", "cmd", installCmd, "exit_code", code, "error", err)
	if err != nil {
		return fmt.Errorf("run aqua install: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("aqua install exited with status %d", code)
	}
	return nil
}

func installMise(ctx context.Context, sess *shellsession.Session, misePath string) error {
	fmt.Printf("Installing mise tools from %s...\n", misePath)
	if err := pushFile(ctx, sess, misePath, remoteMiseConfigPath); err != nil {
		return fmt.Errorf("upload mise config: %w", err)
	}

	code, err := sess.RunAndWait(ctx, "mise install", os.Stdout)
	slog.Debug("remote command finished", "cmd", "mise install", "exit_code", code, "error", err)
	if err != nil {
		return fmt.Errorf("run mise install: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("mise install exited with status %d", code)
	}
	return nil
}

// pushFile writes localPath's contents to remotePath inside the MicroVM by
// base64-encoding it into a shell heredoc over the SHELL_INGRESS PTY. This is
// only suitable for small text files (aqua/mise config is typically a few
// KB); general-purpose file transfer (bivouac cp) is intentionally not
// implemented yet.
func pushFile(ctx context.Context, sess *shellsession.Session, localPath, remotePath string) error {
	content, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", localPath, err)
	}
	encoded := base64.StdEncoding.EncodeToString(content)

	cmd := fmt.Sprintf(
		"mkdir -p \"$(dirname %q)\" && base64 -d > %q <<'BIVOUAC_B64'\n%s\nBIVOUAC_B64",
		remotePath, remotePath, encoded,
	)

	var out bytes.Buffer
	code, err := sess.RunAndWait(ctx, cmd, &out)
	// File contents are not logged, only sizes and paths.
	slog.Debug("pushed file to microvm",
		"local", localPath, "remote", remotePath, "bytes", len(content), "exit_code", code, "error", err)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("remote write to %s failed (exit %d): %s", remotePath, code, out.String())
	}
	return nil
}

func resolveConfigPath(explicit string, candidates []string) (path string, found bool, err error) {
	if explicit != "" {
		if _, statErr := os.Stat(explicit); statErr != nil {
			return "", false, fmt.Errorf("config file %s: %w", explicit, statErr)
		}
		return explicit, true, nil
	}
	for _, c := range candidates {
		if _, statErr := os.Stat(c); statErr == nil {
			return c, true, nil
		}
	}
	return "", false, nil
}
