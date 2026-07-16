package shellsession

import (
	"bytes"
	"strconv"
)

// markerScanner incrementally scans a byte stream for a fixed marker
// substring followed by ":<exit code digits>", splitting each chunk fed to
// it into the portion safe to display immediately and the portion that must
// be held back because it might be an unmatched prefix of the marker.
//
// This lets RunAndWait stream a remote command's output live while still
// reliably detecting completion, even when the marker is split across
// multiple WebSocket frames.
type markerScanner struct {
	marker string
	buf    []byte
}

func newMarkerScanner(marker string) *markerScanner {
	return &markerScanner{marker: marker}
}

// feed appends data to the scanner's internal buffer and returns the prefix
// that is now safe to display. If the marker, its ":" separator, and a
// complete (delimiter-terminated) exit code digit sequence have all been
// observed -- possibly spread across several feed calls -- done is true and
// code holds the parsed exit code; visible in that case is everything before
// the marker accumulated since the last call.
//
// The exit code must contain at least one digit and be followed by at least
// one more byte (its terminating newline) before it is considered complete,
// since "4" could still grow into "42" on the next feed call.
//
// A marker occurrence NOT followed by ":<digits>" is treated as spurious and
// scanned past rather than matched. This is essential, not defensive: the
// remote PTY echoes the wrapped command itself back to the client, and that
// echo contains the literal text `<marker>:%d` (the printf format string,
// with no digits after the colon). Matching it -- as this scanner originally
// did, by accepting an empty digit run -- made RunAndWait return
// immediately with a bogus exit code 0 before the command had produced any
// output, which both scrambled sequential command output attribution and
// masked real exit codes (observed live against AWS SHELL_INGRESS).
func (m *markerScanner) feed(data []byte) (visible []byte, code int, done bool) {
	m.buf = append(m.buf, data...)

	search := 0
	for {
		rel := bytes.Index(m.buf[search:], []byte(m.marker))
		if rel < 0 {
			holdBack := len(m.marker) - 1
			if holdBack > len(m.buf) {
				holdBack = len(m.buf)
			}
			visible = m.buf[:len(m.buf)-holdBack]
			m.buf = append([]byte(nil), m.buf[len(m.buf)-holdBack:]...)
			return visible, 0, false
		}
		idx := search + rel
		rest := m.buf[idx+len(m.marker):]

		if len(rest) == 0 {
			// Marker seen but the ":" hasn't arrived yet: hold everything
			// from the marker on and wait for more data.
			visible = m.buf[:idx]
			m.buf = append([]byte(nil), m.buf[idx:]...)
			return visible, 0, false
		}
		if rest[0] != ':' {
			// Not the real completion marker (e.g. the marker text embedded
			// in some other output); keep scanning past this occurrence.
			search = idx + len(m.marker)
			continue
		}

		digits := rest[1:]
		end := 0
		for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
			end++
		}
		if end == len(digits) {
			// The digit run (possibly still empty) extends to the end of the
			// buffer, so it isn't known to be complete: wait for more data.
			// Keep the marker itself buffered so the next call resumes from
			// this occurrence.
			visible = m.buf[:idx]
			m.buf = append([]byte(nil), m.buf[idx:]...)
			return visible, 0, false
		}
		if end == 0 {
			// ":" followed by a non-digit -- the echoed "<marker>:%d" case.
			// Spurious; keep scanning past it.
			search = idx + len(m.marker)
			continue
		}

		visible = m.buf[:idx]
		code, _ = strconv.Atoi(string(digits[:end]))
		return visible, code, true
	}
}
