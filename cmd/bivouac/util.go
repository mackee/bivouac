package main

import (
	"crypto/rand"
	"encoding/hex"
)

// randomID returns a short random hex string, used to namespace scratch
// S3 keys and avoid collisions between concurrent builds.
func randomID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand.Read failing is effectively unrecoverable on any
		// supported platform; fall back to a fixed value rather than panic.
		return "00000000"
	}
	return hex.EncodeToString(b)
}
