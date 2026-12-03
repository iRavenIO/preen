//go:build !preentest

package datafile

import "crypto/ed25519"

// maxInflated caps the decompressed body. A constant in a release build.
const maxInflated int64 = 1 << 30

// activeKey is the built-in key. A release build has no way to change it.
func activeKey() ed25519.PublicKey { return TrustedKey() }

// testBuiltIn has no answer in a release build.
func testBuiltIn(string) (string, bool) { return "", false }
