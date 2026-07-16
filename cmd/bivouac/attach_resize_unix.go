//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/mackee/bivouac/internal/shellsession"
)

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
