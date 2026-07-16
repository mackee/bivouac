//go:build windows

package main

import "github.com/mackee/bivouac/internal/shellsession"

// Windows has no SIGWINCH equivalent. attachInteractive still sends the
// terminal's initial size before entering the session.
func watchResize(_ int, _ chan<- shellsession.Size) (stop func()) {
	return func() {}
}
