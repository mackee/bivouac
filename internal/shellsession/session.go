// Package shellsession implements the client side of AWS Lambda MicroVMs'
// SHELL_INGRESS protocol: a WebSocket connection to a MicroVM's PTY.
//
// Protocol (reverse-engineered from public documentation and third-party
// write-ups, since AWS does not ship a client library for it):
//   - Connect to wss://<endpoint>/shell with an "X-aws-proxy-auth" header
//     carrying a token from CreateMicrovmShellAuthToken.
//   - The server sends one text frame first: {"type":"session_init","session_id":"..."}.
//   - After that, binary frames carry raw PTY bytes in both directions.
//   - A text frame {"type":"resize","cols":N,"rows":N} resizes the PTY.
package shellsession

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/coder/websocket"
)

// Session is an open connection to a MicroVM's SHELL_INGRESS PTY.
type Session struct {
	conn      *websocket.Conn
	sessionID string
}

type sessionInitMsg struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
}

// Dial opens a shell session against endpoint (as returned by RunMicrovm /
// GetMicrovm, without a scheme) using an auth token from
// CreateMicrovmShellAuthToken.
func Dial(ctx context.Context, endpoint, token string) (*Session, error) {
	return dial(ctx, "wss://"+endpoint+"/shell", token)
}

// dial does the actual WebSocket handshake and session_init handshake against
// url. Split out from Dial so tests can point it at a ws:// test server
// instead of always forcing wss://.
func dial(ctx context.Context, url, token string) (*Session, error) {
	// The token value itself is never logged.
	slog.Debug("dialing shell session", "url", url, "token_present", token != "")
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"X-aws-proxy-auth": []string{token}},
	})
	if err != nil {
		return nil, fmt.Errorf("dial shell session at %s: %w", url, err)
	}

	typ, data, err := conn.Read(ctx)
	if err != nil {
		conn.Close(websocket.StatusInternalError, "")
		return nil, fmt.Errorf("read session_init: %w", err)
	}
	if typ != websocket.MessageText {
		conn.Close(websocket.StatusInternalError, "")
		return nil, fmt.Errorf("expected text session_init frame, got frame type %v", typ)
	}

	var init sessionInitMsg
	if err := json.Unmarshal(data, &init); err != nil {
		conn.Close(websocket.StatusInternalError, "")
		return nil, fmt.Errorf("parse session_init frame %q: %w", data, err)
	}
	if init.Type != "session_init" {
		conn.Close(websocket.StatusInternalError, "")
		return nil, fmt.Errorf("expected session_init frame, got type %q", init.Type)
	}

	slog.Debug("shell session established", "session_id", init.SessionID)
	return &Session{conn: conn, sessionID: init.SessionID}, nil
}

// Close closes the underlying WebSocket connection.
func (s *Session) Close() error {
	slog.Debug("closing shell session", "session_id", s.sessionID)
	return s.conn.Close(websocket.StatusNormalClosure, "")
}

// Size is a terminal size in character cells.
type Size struct {
	Cols int
	Rows int
}

type resizeMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// Resize sends a PTY resize control frame.
func (s *Session) Resize(ctx context.Context, sz Size) error {
	slog.Debug("sending pty resize", "session_id", s.sessionID, "cols", sz.Cols, "rows", sz.Rows)
	b, err := json.Marshal(resizeMsg{Type: "resize", Cols: sz.Cols, Rows: sz.Rows})
	if err != nil {
		return err
	}
	return s.conn.Write(ctx, websocket.MessageText, b)
}

// Write sends raw bytes to the remote PTY's stdin (a binary frame).
func (s *Session) Write(ctx context.Context, p []byte) error {
	return s.conn.Write(ctx, websocket.MessageBinary, p)
}

// ReadOutput blocks for the next frame from the remote PTY. It returns
// ok=false for non-binary frames, which callers should simply skip.
func (s *Session) ReadOutput(ctx context.Context) (data []byte, ok bool, err error) {
	typ, data, err := s.conn.Read(ctx)
	if err != nil {
		return nil, false, err
	}
	return data, typ == websocket.MessageBinary, nil
}
