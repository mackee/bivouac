package shellsession

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// notifyWriter is a thread-safe io.Writer that signals ch (non-blocking)
// every time Write is called, so tests can wait for asynchronously-arriving
// data instead of sleeping and polling.
type notifyWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
	ch  chan struct{}
}

func newNotifyWriter() *notifyWriter {
	return &notifyWriter{ch: make(chan struct{}, 1)}
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	select {
	case w.ch <- struct{}{}:
	default:
	}
	return n, err
}

func (w *notifyWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func waitFor(t *testing.T, ch <-chan struct{}, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		if cond() {
			return
		}
		select {
		case <-ch:
			// loop around and re-check cond
		case <-deadline:
			t.Fatalf("timed out waiting for condition")
		}
	}
}

func TestInteractive_EchoAndResizeThenCleanEOF(t *testing.T) {
	resizeRecv := make(chan resizeMsg, 4)

	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-1"}`))
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			switch typ {
			case websocket.MessageBinary:
				conn.Write(ctx, websocket.MessageBinary, data) // echo
			case websocket.MessageText:
				var rm resizeMsg
				if json.Unmarshal(data, &rm) == nil {
					resizeRecv <- rm
				}
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	stdinR, stdinW := io.Pipe()
	stdout := newNotifyWriter()
	resizeCh := make(chan Size, 1)
	resizeCh <- Size{Cols: 120, Rows: 40}

	interactiveErr := make(chan error, 1)
	go func() {
		interactiveErr <- sess.Interactive(ctx, stdinR, stdout, resizeCh)
	}()

	// Confirm the resize control frame reached the server.
	select {
	case rm := <-resizeRecv:
		if rm.Type != "resize" || rm.Cols != 120 || rm.Rows != 40 {
			t.Errorf("resize = %+v, want {resize 120 40}", rm)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for resize frame at server")
	}

	// Confirm stdin bytes make it to the server and back via echo.
	if _, err := stdinW.Write([]byte("ping")); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	waitFor(t, stdout.ch, 5*time.Second, func() bool { return stdout.String() == "ping" })

	// Closing stdin should end Interactive cleanly (EOF is not an error).
	if err := stdinW.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}

	select {
	case err := <-interactiveErr:
		if err != nil {
			t.Errorf("Interactive() = %v, want nil after clean stdin EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Interactive to return")
	}
}

func TestInteractive_DetachKeyEndsSessionWithoutServerClosing(t *testing.T) {
	// Regression test: AWS's SHELL_INGRESS endpoint doesn't necessarily close
	// the WebSocket when the remote shell process exits, so Interactive must
	// not depend on the server closing the connection to end a session --
	// this fake server deliberately never closes or responds, matching that
	// failure mode, and only the detach key should end Interactive.
	received := make(chan []byte, 1)
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-1"}`))
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				received <- append([]byte(nil), data...)
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	stdinR, stdinW := io.Pipe()
	stdout := newNotifyWriter()
	resizeCh := make(chan Size, 1)

	interactiveErr := make(chan error, 1)
	go func() {
		interactiveErr <- sess.Interactive(ctx, stdinR, stdout, resizeCh)
	}()

	go func() {
		stdinW.Write([]byte("ab"))
		stdinW.Write([]byte{detachByte})
		stdinW.Write([]byte("cd")) // must never reach the server
	}()

	select {
	case got := <-received:
		if string(got) != "ab" {
			t.Errorf("server received %q, want %q (nothing at or after the detach byte)", got, "ab")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the pre-detach bytes to reach the server")
	}

	select {
	case err := <-interactiveErr:
		if !errors.Is(err, ErrDetached) {
			t.Errorf("Interactive() = %v, want ErrDetached", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Interactive to return after the detach key -- it may be waiting on the server to close the connection, which it never does")
	}

	select {
	case <-received:
		t.Error("server received a second message; \"cd\" after the detach byte should never have been sent")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestRunAndWait_StreamsOutputAndDetectsExitCode(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-1"}`))

		typ, data, err := conn.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		marker := extractMarker(t, string(data))

		conn.Write(ctx, websocket.MessageBinary, []byte("hello from remote\n"))
		conn.Write(ctx, websocket.MessageBinary, []byte(marker+":0\n"))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	var out bytes.Buffer
	code, err := sess.RunAndWait(ctx, "echo hi", &out)
	if err != nil {
		t.Fatalf("RunAndWait: %v", err)
	}
	if code != 0 {
		t.Errorf("code = %d, want 0", code)
	}
	if got := out.String(); got != "hello from remote\n" {
		t.Errorf("out = %q, want %q", got, "hello from remote\n")
	}
}

func TestRunAndWait_NonZeroExitCode(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-1"}`))

		typ, data, err := conn.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		marker := extractMarker(t, string(data))

		conn.Write(ctx, websocket.MessageBinary, []byte("boom\n"))
		conn.Write(ctx, websocket.MessageBinary, []byte(marker+":127\n"))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	var out bytes.Buffer
	code, err := sess.RunAndWait(ctx, "false", &out)
	if err != nil {
		t.Fatalf("RunAndWait: %v", err)
	}
	if code != 127 {
		t.Errorf("code = %d, want 127", code)
	}
}

func TestRunAndWait_MarkerSplitAcrossFrames(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-1"}`))

		typ, data, err := conn.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		marker := extractMarker(t, string(data))

		conn.Write(ctx, websocket.MessageBinary, []byte("partial output\n"))
		full := marker + ":42\n"
		mid := len(full) / 2
		// Send the marker split across two separate WebSocket frames to
		// exercise RunAndWait's streaming detection over a real connection
		// (marker_test.go covers the scanner itself in isolation).
		conn.Write(ctx, websocket.MessageBinary, []byte(full[:mid]))
		conn.Write(ctx, websocket.MessageBinary, []byte(full[mid:]))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	var out bytes.Buffer
	code, err := sess.RunAndWait(ctx, "something", &out)
	if err != nil {
		t.Fatalf("RunAndWait: %v", err)
	}
	if code != 42 {
		t.Errorf("code = %d, want 42", code)
	}
	if got := out.String(); got != "partial output\n" {
		t.Errorf("out = %q, want %q", got, "partial output\n")
	}
}

// extractMarker pulls the marker nonce back out of RunAndWait's wrapped
// command text (`{ cmd\n}; printf '\n<marker>:%d\n' $?\n`), since the marker
// is generated randomly inside RunAndWait and the test server needs to echo
// it back to signal completion.
func extractMarker(t *testing.T, wrapped string) string {
	t.Helper()
	// The "\n" here is the literal two-byte sequence backslash+n, matching
	// RunAndWait's `printf '\n%s:%%d\n' $?` -- it's shell-escape syntax meant
	// for the remote printf to interpret, not a Go newline escape.
	const prefix = "printf '\\n"
	const suffix = ":%d\\n' $?"
	i := strings.Index(wrapped, prefix)
	j := strings.Index(wrapped, suffix)
	if i < 0 || j < 0 || j <= i+len(prefix) {
		t.Fatalf("could not extract marker from wrapped command %q", wrapped)
	}
	return wrapped[i+len(prefix) : j]
}
