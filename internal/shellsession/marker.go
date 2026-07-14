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
// The exit code must be followed by at least one more byte (its terminating
// newline) before it is considered complete, since "4" could still grow into
// "42" on the next feed call.
func (m *markerScanner) feed(data []byte) (visible []byte, code int, done bool) {
	m.buf = append(m.buf, data...)

	idx := bytes.Index(m.buf, []byte(m.marker))
	if idx < 0 {
		holdBack := len(m.marker) - 1
		if holdBack > len(m.buf) {
			holdBack = len(m.buf)
		}
		visible = m.buf[:len(m.buf)-holdBack]
		m.buf = append([]byte(nil), m.buf[len(m.buf)-holdBack:]...)
		return visible, 0, false
	}

	visible = m.buf[:idx]
	rest := bytes.TrimPrefix(m.buf[idx+len(m.marker):], []byte(":"))

	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == len(rest) {
		// Either no digits observed yet, or the digit run isn't known to be
		// complete: wait for more data before declaring done. Keep the
		// marker itself (and whatever digits we've seen) buffered so the
		// next call resumes the search from idx=0 instead of re-matching.
		m.buf = m.buf[idx:]
		return visible, 0, false
	}

	code, _ = strconv.Atoi(string(rest[:end]))
	return visible, code, true
}
