package ignore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
)

// The keep list reaches the root helper as data in the scan request. A request
// names no path, so an entry travels as digests: the SHA-256 of the file and the
// SHA-256 of its path, or for a key entry the SHA-256 of the key. The helper
// compares them with the same digests of what its scan finds. It never opens a
// path that came from a client.

// MaxDigests is the most lines one request carries. A request is at most 64 KiB.
const MaxDigests = 400

var digestRE = regexp.MustCompile(`^([0-9a-f]{64}:[0-9a-f]{64}|k:[0-9a-f]{64})$`)

// ErrBadDigest is the error for a line that is not one of the two forms.
var ErrBadDigest = errors.New("a keep line is a file hash and a path hash, or k: and a key hash")

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func fileDigest(sha, path string) string { return sha + ":" + hexSum(path) }
func keyDigest(key string) string        { return "k:" + hexSum(key) }

// Digests turns well-formed entries into request lines, at most MaxDigests. all
// is false when entries were left out because of that bound.
func Digests(es []Entry) (lines []string, all bool) {
	for _, e := range es {
		if Check(e) != nil {
			continue
		}
		if len(lines) == MaxDigests {
			return lines, false
		}
		if e.Key != "" {
			lines = append(lines, keyDigest(e.Key))
		} else {
			lines = append(lines, fileDigest(e.SHA256, e.Path))
		}
	}
	return lines, true
}

// CheckDigest says whether a request line is one of the two forms.
func CheckDigest(s string) error {
	if !digestRE.MatchString(s) {
		return ErrBadDigest
	}
	return nil
}

// DigestMatcher is the keep list as the helper holds it for one scan.
type DigestMatcher map[string]bool

// NewDigestMatcher reads request lines. A line that is not well formed, or more
// than MaxDigests lines, is an error and no matcher is made.
func NewDigestMatcher(lines []string) (DigestMatcher, error) {
	if len(lines) > MaxDigests {
		return nil, errors.New("too many keep lines")
	}
	m := make(DigestMatcher, len(lines))
	for _, l := range lines {
		if err := CheckDigest(l); err != nil {
			return nil, err
		}
		m[l] = true
	}
	return m, nil
}

// Has says whether a file with this SHA-256 at this path was kept.
func (m DigestMatcher) Has(sha256, path string) bool { return m[fileDigest(sha256, path)] }

// HasKey says whether a finding with this key was kept.
func (m DigestMatcher) HasKey(key string) bool { return key != "" && m[keyDigest(key)] }
