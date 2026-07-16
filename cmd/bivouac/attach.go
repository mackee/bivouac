package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/mackee/bivouac/internal/shellsession"
	"github.com/mackee/bivouac/internal/state"
)

// shellAuthTokenHeader is the map key CreateMicrovmShellAuthToken returns the
// token under, matching the "X-aws-proxy-auth" header it must be sent back in.
const shellAuthTokenHeader = "X-aws-proxy-auth"

// shellTokenExpirationMinutes is generous since a long-running attach session
// only needs the token to authenticate the initial WebSocket handshake.
const shellTokenExpirationMinutes = 60

// procOneEnvironScript re-exports the container's real environment (PID 1's
// -- i.e. whatever the Dockerfile's ENV instructions, or the MicroVM image's
// own EnvironmentVariables, actually set) into the current shell.
//
// This is sent as part of the bootstrap for every SHELL_INGRESS session
// bivouac opens (both interactive attach and the provisioning session in
// provision.go), because that shell does not inherit them on its own
// (confirmed experimentally: SHELL_INGRESS appears to join the running
// container's namespaces -- same filesystem, same PID 1 -- without copying
// PID 1's environment into the new shell process, the way e.g. `docker exec`
// does by default). Reading /proc/1/environ directly means bivouac doesn't
// need config to duplicate whatever the image's Dockerfile already declares;
// only things not baked into the image need to go in session_env.
//
// Guarded on $BASH_VERSION since it relies on bash's read -d (NUL delimiter)
// for NUL-delimited parsing (/proc/*/environ entries are NUL-separated, and
// POSIX sh's `read` has no equivalent). Silently skipped otherwise, since
// this is inherently best-effort -- see session_env for an explicit
// alternative that doesn't depend on it.
const procOneEnvironScript = `if [ -n "$BASH_VERSION" ] && [ -r /proc/1/environ ]; then
  while IFS='=' read -r -d '' _bivouac_k _bivouac_v; do
    export "$_bivouac_k=$_bivouac_v"
  done < /proc/1/environ
  unset _bivouac_k _bivouac_v
fi
`

// sendSessionBootstrap injects, in order: a re-export of PID 1's real
// environment (procOneEnvironScript), then `export KEY="VALUE"` for every
// entry in env (the config file's session_env, sorted by key for
// deterministic output, applied after -- and so overriding -- whatever came
// from PID 1's environment), then `clear` to scroll all of the above out of
// view before the user actually starts looking at the terminal, then --
// if attachShell is non-empty -- `exec`s it (e.g. "bash --login"). `exec`
// replaces the process but inherits its already-exported environment, so
// the shell it starts still has everything set up above; running it as a
// login shell additionally sources the shell's own startup files
// (confirmed for bash: /etc/profile's pathmunge only prepends missing
// directories, it doesn't clobber a PATH already exported before the exec).
func sendSessionBootstrap(ctx context.Context, sess *shellsession.Session, env map[string]string, attachShell string) error {
	if err := sess.Write(ctx, []byte(buildSessionBootstrapScript(env, attachShell))); err != nil {
		return fmt.Errorf("bootstrap session environment: %w", err)
	}
	// session_env values may hold credentials, so only key count is logged.
	slog.Debug("session bootstrap sent", "session_env_keys", len(env), "attach_shell", attachShell)
	return nil
}

// buildSessionBootstrapScript renders the full bootstrap script sent by
// sendSessionBootstrap. Split out as a pure function so it's testable
// without a live WebSocket session.
func buildSessionBootstrapScript(env map[string]string, attachShell string) string {
	var b strings.Builder
	b.WriteString(procOneEnvironScript)
	b.WriteString(buildSessionEnvScript(env))
	b.WriteString("clear\n")
	if attachShell != "" {
		fmt.Fprintf(&b, "exec %s\n", attachShell)
	}
	return b.String()
}

// buildSessionEnvScript renders env as `export KEY="VALUE"` lines, one per
// entry, sorted by key for deterministic output (map iteration order isn't).
// Returns "" for an empty map so callers can skip writing anything at all.
func buildSessionEnvScript(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}

	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		// The leading space keeps each line out of shell history on the
		// (common) setup where HISTCONTROL/HISTIGNORE ignores
		// space-prefixed commands. Values may reference other shell
		// variables (e.g. "$HOME/.local/bin:$PATH") -- double quotes
		// preserve that expansion in the remote shell rather than bivouac
		// expanding it locally.
		escaped := strings.ReplaceAll(env[k], `"`, `\"`)
		fmt.Fprintf(&b, " export %s=\"%s\"\n", k, escaped)
	}
	return b.String()
}

func newAttachCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "attach NAME",
		Short: "Attach an interactive shell to a running MicroVM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			inst, ok := app.store.Get(name)
			if !ok {
				return fmt.Errorf("no locally tracked instance named %q (see `bivouac ls`)", name)
			}
			return attachInteractive(cmd.Context(), app, inst)
		},
	}
}

// attachInteractive opens a SHELL_INGRESS session to inst and pumps it
// against the local terminal until the session ends. Shared by `bivouac
// attach` and the default (non-detached) behavior of `bivouac run`.
func attachInteractive(ctx context.Context, app *appContext, inst state.Instance) error {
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

	stdinFd := int(os.Stdin.Fd())
	restore, err := makeRawIfTerminal(stdinFd)
	if err != nil {
		return err
	}
	defer restore()

	resizeCh := make(chan shellsession.Size, 1)
	stopResize := watchResize(stdinFd, resizeCh)
	defer stopResize()

	if sz, ok := currentSize(stdinFd); ok {
		resizeCh <- sz
	}

	fmt.Fprintf(os.Stderr, "Attached to %q. Press Ctrl-] to detach (the MicroVM keeps running).\r\n", inst.Name)
	err = sess.Interactive(ctx, os.Stdin, os.Stdout, resizeCh)
	if errors.Is(err, shellsession.ErrDetached) {
		fmt.Fprintf(os.Stderr, "\r\nDetached from %q. Reattach with `bivouac attach %s`.\r\n", inst.Name, inst.Name)
		return nil
	}
	return err
}

// makeRawIfTerminal puts fd into raw mode if it is a terminal, returning a
// restore function. If fd is not a terminal (e.g. stdin is piped), it is a
// no-op so scripted use of `attach`/`run` still works.
func makeRawIfTerminal(fd int) (restore func(), err error) {
	if !term.IsTerminal(fd) {
		return func() {}, nil
	}
	prev, err := term.MakeRaw(fd)
	if err != nil {
		return nil, fmt.Errorf("set terminal to raw mode: %w", err)
	}
	return func() { _ = term.Restore(fd, prev) }, nil
}

func currentSize(fd int) (shellsession.Size, bool) {
	if !term.IsTerminal(fd) {
		return shellsession.Size{}, false
	}
	cols, rows, err := term.GetSize(fd)
	if err != nil {
		return shellsession.Size{}, false
	}
	return shellsession.Size{Cols: cols, Rows: rows}, true
}

// watchResize sends the terminal's current size on ch whenever the process
// receives SIGWINCH. It returns a function that stops the watch.
func watchResize(fd int, ch chan<- shellsession.Size) (stop func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)

	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-sig:
				if sz, ok := currentSize(fd); ok {
					select {
					case ch <- sz:
					default:
					}
				}
			case <-done:
				return
			}
		}
	}()

	return func() {
		signal.Stop(sig)
		close(done)
	}
}
