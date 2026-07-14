package shellsession

import (
	"bytes"
	"testing"
)

func TestMarkerScannerSingleChunk(t *testing.T) {
	s := newMarkerScanner("__END_abc__")
	visible, code, done := s.feed([]byte("hello world\n__END_abc__:0\n"))
	if !done {
		t.Fatalf("expected done=true")
	}
	if got := string(visible); got != "hello world\n" {
		t.Errorf("visible = %q, want %q", got, "hello world\n")
	}
	if code != 0 {
		t.Errorf("code = %d, want 0", code)
	}
}

func TestMarkerScannerNonZeroExitCode(t *testing.T) {
	s := newMarkerScanner("__END_abc__")
	_, code, done := s.feed([]byte("boom\n__END_abc__:127\n"))
	if !done {
		t.Fatalf("expected done=true")
	}
	if code != 127 {
		t.Errorf("code = %d, want 127", code)
	}
}

func TestMarkerScannerSplitAcrossChunks(t *testing.T) {
	s := newMarkerScanner("__END_abc__")
	marker := "__END_abc__:42\n"
	full := "some output before the marker\n" + marker

	var all []byte
	var finalCode int
	var finalDone bool
	// Feed one byte at a time to exercise the worst-case split.
	for i := 0; i < len(full); i++ {
		visible, code, done := s.feed([]byte{full[i]})
		all = append(all, visible...)
		if done {
			finalCode = code
			finalDone = true
			break
		}
	}

	if !finalDone {
		t.Fatalf("expected scanner to report done")
	}
	if finalCode != 42 {
		t.Errorf("code = %d, want 42", finalCode)
	}
	if got := string(all); got != "some output before the marker\n" {
		t.Errorf("visible = %q, want %q", got, "some output before the marker\n")
	}
}

func TestMarkerScannerNeverEmitsPartialMarker(t *testing.T) {
	s := newMarkerScanner("__END_abc__")
	// Feed a prefix of the marker that should never appear in visible output,
	// even though the marker is not yet complete.
	visible, _, done := s.feed([]byte("output __END_a"))
	if done {
		t.Fatalf("expected done=false")
	}
	if bytes.Contains(visible, []byte("__END_a")) {
		t.Errorf("visible unexpectedly contains partial marker: %q", visible)
	}
	// The scanner conservatively holds back len(marker)-1 bytes whenever the
	// marker isn't found yet, so only "outp" (14 - 10 held back) is emitted
	// on this call; "output " would arrive on a later call once the marker
	// is ruled out or confirmed.
	if got := string(visible); got != "outp" {
		t.Errorf("visible = %q, want %q", got, "outp")
	}
}
