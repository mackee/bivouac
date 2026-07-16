package shellsession

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/coder/websocket"
)

// detachByte is Ctrl-] (ASCII 0x1D), the classic telnet/console escape
// character. Typed while attached, it ends the local session without
// affecting the remote MicroVM.
const detachByte = 0x1D

// ErrDetached is returned by Interactive when the user detaches via
// detachByte, as opposed to the connection closing or erroring on its own.
//
// A client can't rely on the remote shell process exiting ("exit", Ctrl-D)
// to end the session: AWS's SHELL_INGRESS endpoint doesn't necessarily close
// the WebSocket connection when the PTY's foreground process exits, so a
// client that only waits for the connection to close can hang indefinitely.
// Detaching is the reliable way to end an interactive session client-side.
var ErrDetached = errors.New("detached")

// Interactive pumps stdin to the remote PTY and remote PTY output to stdout
// until the connection closes, ctx is canceled, stdin reaches EOF, or the
// user types detachByte. Resize events sent on resize are forwarded as PTY
// resize control frames. It is meant to back an interactive `attach`-style
// command; callers are responsible for putting the local terminal into raw
// mode beforehand.
func (s *Session) Interactive(ctx context.Context, stdin io.Reader, stdout io.Writer, resize <-chan Size) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)

	go func() {
		for {
			data, ok, err := s.ReadOutput(ctx)
			if err != nil {
				errCh <- err
				return
			}
			if !ok {
				continue
			}
			if _, err := stdout.Write(data); err != nil {
				errCh <- err
				return
			}
		}
	}()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := stdin.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if idx := bytes.IndexByte(chunk, detachByte); idx >= 0 {
					if idx > 0 {
						if werr := s.Write(ctx, chunk[:idx]); werr != nil {
							errCh <- werr
							return
						}
					}
					errCh <- ErrDetached
					return
				}
				if werr := s.Write(ctx, chunk); werr != nil {
					errCh <- werr
					return
				}
			}
			if err != nil {
				errCh <- err
				return
			}
		}
	}()

	go func() {
		for {
			select {
			case sz, ok := <-resize:
				if !ok {
					return
				}
				_ = s.Resize(ctx, sz)
			case <-ctx.Done():
				return
			}
		}
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, ErrDetached) {
			return ErrDetached
		}
		return normalizeSessionEnd(err)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// normalizeSessionEnd treats EOF (local stdin closed) and a normal WebSocket
// close as a clean end of session rather than an error.
func normalizeSessionEnd(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	var closeErr websocket.CloseError
	if errors.As(err, &closeErr) {
		return nil
	}
	return err
}

// RunAndWait sends cmd to the remote shell wrapped in a marker so the exit
// code can be recovered from the PTY's plain text output stream, streams
// everything the command prints to out as it arrives, and returns once the
// marker (and therefore the command) has completed.
func (s *Session) RunAndWait(ctx context.Context, cmd string, out io.Writer) (exitCode int, err error) {
	nonce, err := randomNonce()
	if err != nil {
		return 0, err
	}
	marker := "__bivouac_end_" + nonce + "__"
	wrapped := fmt.Sprintf("{ %s\n}; printf '\\n%s:%%d\\n' $?\n", cmd, marker)

	if err := s.Write(ctx, []byte(wrapped)); err != nil {
		return 0, fmt.Errorf("send command: %w", err)
	}
	// cmd itself is not logged: callers may embed credentials in command
	// lines (e.g. cp's WebDAV daemon start).
	slog.Debug("run-and-wait command sent", "session_id", s.sessionID, "marker", marker, "cmd_len", len(cmd))

	scanner := newMarkerScanner(marker)
	for {
		data, ok, err := s.ReadOutput(ctx)
		if err != nil {
			return 0, fmt.Errorf("read command output: %w", err)
		}
		if !ok {
			continue
		}

		visible, code, done := scanner.feed(data)
		if len(visible) > 0 {
			if _, werr := out.Write(visible); werr != nil {
				return 0, werr
			}
		}
		if done {
			slog.Debug("run-and-wait marker detected", "session_id", s.sessionID, "marker", marker, "exit_code", code)
			return code, nil
		}
	}
}

func randomNonce() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate marker nonce: %w", err)
	}
	return hex.EncodeToString(b), nil
}
