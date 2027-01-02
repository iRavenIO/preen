// Package selfupdate finds, checks and installs a newer version of Preen itself.
//
// The engine of the person looks for it and downloads it. The helper checks the
// package again and installs it as root, because the app in /Applications
// belongs to root.
package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// The one place that says where Preen gets its own updates from. Another
// server means changing these two lines.
const (
	LatestURL    = "https://api.github.com/repos/iRavenIO/preen/releases/latest"
	downloadRoot = "https://github.com/iRavenIO/preen/releases/download/"
)

// MaxPackage is the most bytes a package may have.
const MaxPackage = 512 << 20

// ErrAnswer is an answer of the source that is not a release as Preen
// publishes it.
var ErrAnswer = errors.New("selfupdate: the answer is not a release of Preen")

// Release is one published version.
type Release struct {
	Version string
	URL     string
	Size    int64
	SHA256  string // 64 lower-case hex digits
}

var (
	versionForm = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
	sumForm     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Newer says whether version a comes after b. Both are X.Y.Z; anything else is
// never newer and never older, so a build without a version is left alone.
func Newer(a, b string) bool {
	x, y := versionForm.FindStringSubmatch(a), versionForm.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p > q
		}
	}
	return false
}

// Feed reads a small answer from the internet; updates.Client does it.
type Feed interface {
	Feed(ctx context.Context, address string) ([]byte, error)
}

// Latest asks the source for the newest release.
func Latest(ctx context.Context, f Feed) (Release, error) {
	body, err := f.Feed(ctx, LatestURL)
	if err != nil {
		return Release{}, err
	}
	return parse(body)
}

// parse takes only a release as release.yml makes it: finished, with a plain
// version and one package under the address that belongs to that version.
func parse(body []byte) (Release, error) {
	var m struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if json.Unmarshal(body, &m) != nil || m.Draft || m.Prerelease || !versionForm.MatchString(m.Tag) {
		return Release{}, ErrAnswer
	}
	name := "Preen-" + m.Tag + ".pkg"
	var found []Release
	for _, a := range m.Assets {
		if a.Name != name {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok || !sumForm.MatchString(sum) || a.Size < 1 || a.Size > MaxPackage || a.State != "uploaded" ||
			a.URL != downloadRoot+m.Tag+"/"+name {
			return Release{}, ErrAnswer
		}
		found = append(found, Release{Version: m.Tag, URL: a.URL, Size: a.Size, SHA256: sum})
	}
	if len(found) != 1 {
		return Release{}, ErrAnswer
	}
	return found[0], nil
}
