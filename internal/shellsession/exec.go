package shellsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/coder/websocket"
)

// Interactive pumps stdin to the remote PTY and remote PTY output to stdout
// until the connection closes, ctx is canceled, or stdin reaches EOF. Resize
// events sent on resize are forwarded as PTY resize control frames. It is
// meant to back an interactive `attach`-style command; callers are
// responsible for putting the local terminal into raw mode beforehand.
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
				if werr := s.Write(ctx, buf[:n]); werr != nil {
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
