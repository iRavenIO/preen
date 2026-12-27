package datafile

import (
	"crypto/ed25519"
	"encoding/base64"
)

// PublicKeyBase64 is the key that signs Preen's data files. The private half
// lives in Vault and is used only by the build tool.
const PublicKeyBase64 = "Y3ldrGnnkd1llYEIpo8M0AfVCSUTCFVO+EvH/T8W114="

// TrustedKey returns the built-in public key.
func TrustedKey() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(PublicKeyBase64)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("datafile: built-in key is not valid")
	}
	return ed25519.PublicKey(b)
}
