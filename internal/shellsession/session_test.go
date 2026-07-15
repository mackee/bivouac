package shellsession

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// newTestServer starts an httptest server that accepts a single WebSocket
// connection per request and hands it to handle. It returns the server (so
// callers can build a ws:// URL from it) and a cleanup func.
func newTestServer(t *testing.T, handle func(ctx context.Context, conn *websocket.Conn)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		handle(r.Context(), conn)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/shell"
}

// drainUntilClosed keeps reading (and discarding) frames until the
// connection errors out, e.g. because the client sent a close frame. This
// lets the underlying library complete its close handshake promptly instead
// of the client's Close() blocking for its ~5s internal close timeout
// waiting for a response that never comes.
func drainUntilClosed(ctx context.Context, conn *websocket.Conn) {
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}

func TestDial_Success(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"session_init","session_id":"sess-123"}`))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sess, err := dial(ctx, wsURL(srv), "test-token")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	if sess.sessionID != "sess-123" {
		t.Errorf("sessionID = %q, want sess-123", sess.sessionID)
	}
}

func TestDial_BinarySessionInitRejected(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageBinary, []byte(`{"type":"session_init","session_id":"sess-123"}`))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := dial(ctx, wsURL(srv), "test-token")
	if err == nil {
		t.Fatalf("expected error for binary session_init frame")
	}
	if !strings.Contains(err.Error(), "expected text session_init frame") {
		t.Errorf("err = %v, want mention of expected text frame", err)
	}
}

func TestDial_InvalidJSON(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`not json`))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := dial(ctx, wsURL(srv), "test-token")
	if err == nil {
		t.Fatalf("expected error for invalid JSON session_init frame")
	}
	if !strings.Contains(err.Error(), "parse session_init frame") {
		t.Errorf("err = %v, want mention of parse failure", err)
	}
}

func TestDial_WrongType(t *testing.T) {
	srv := newTestServer(t, func(ctx context.Context, conn *websocket.Conn) {
		conn.Write(ctx, websocket.MessageText, []byte(`{"type":"something_else","session_id":"sess-123"}`))
		drainUntilClosed(ctx, conn)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := dial(ctx, wsURL(srv), "test-token")
	if err == nil {
		t.Fatalf("expected error when type != session_init")
	}
	if !strings.Contains(err.Error(), "expected session_init frame") {
		t.Errorf("err = %v, want mention of expected session_init type", err)
	}
}
