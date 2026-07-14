package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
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

	sess, err := shellsession.Dial(ctx, inst.Endpoint, token)
	if err != nil {
		return err
	}
	defer sess.Close()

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

	fmt.Fprintf(os.Stderr, "Attached to %q. Exit the remote shell to detach.\r\n", inst.Name)
	return sess.Interactive(ctx, os.Stdin, os.Stdout, resizeCh)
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
