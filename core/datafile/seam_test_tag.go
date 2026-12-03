//go:build preentest

package datafile

import (
	"crypto/ed25519"
	"path/filepath"
	"sync"
)

// maxInflated caps the decompressed body. A test build can lower it.
var maxInflated int64 = 1 << 30

var (
	seamMu      sync.Mutex
	seamKey     ed25519.PublicKey
	seamBuiltIn string
)

func activeKey() ed25519.PublicKey {
	seamMu.Lock()
	defer seamMu.Unlock()
	if seamKey != nil {
		return seamKey
	}
	return TrustedKey()
}

func testBuiltIn(kind string) (string, bool) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if seamBuiltIn == "" {
		return "", false
	}
	return filepath.Join(seamBuiltIn, kind+".pdat"), true
}

// SetForTest replaces the trusted key, and the folder that holds the built-in
// files, for the length of a test. An empty folder keeps the real lookup.
func SetForTest(pub ed25519.PublicKey, builtInDir string) (restore func()) {
	seamMu.Lock()
	pk, pb := seamKey, seamBuiltIn
	seamKey, seamBuiltIn = pub, builtInDir
	seamMu.Unlock()
	return func() { seamMu.Lock(); seamKey, seamBuiltIn = pk, pb; seamMu.Unlock() }
}
