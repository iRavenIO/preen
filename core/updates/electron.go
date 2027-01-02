package updates

// An app built with Electron names its feed in
// Contents/Resources/app-update.yml. Preen reads that file and the feed only to
// find a newer version. Nothing signs the feed, so the sum in it only finds a
// damaged download. What makes an update safe to install is the new app itself:
// signed by the same developer as the installed one, taken by Gatekeeper, and
// newer. The updater of such an app asks for no more. A feed without a file that
// Preen can check this way is only told of.

import (
	"crypto/sha512"
	"encoding/base64"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/fsx"
)

// maxAppUpdate is the largest app-update.yml that is read.
const maxAppUpdate = 4096

var (
	githubName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
	plainValue = regexp.MustCompile(`^[^\s&*!|>{}\[\]%@'"#` + "`" + `]*$`)
	numbered   = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){0,3}$`)
)

// appUpdateFeed gives the address of latest-mac.yml that the text of an
// app-update.yml names, or false. It is not a YAML reader: it takes flat
// "key: value" lines of the keys it knows and refuses everything else, so
// anchors, aliases, tags and nesting never reach anything.
func appUpdateFeed(data []byte) (string, bool) {
	if len(data) > maxAppUpdate {
		return "", false
	}
	v := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return "", false
		}
		switch key {
		case "provider", "url", "owner", "repo", "channel", "updaterCacheDirName", "private":
		default:
			return "", false
		}
		value = strings.TrimSpace(value)
		if n := len(value); n >= 2 && (value[0] == '\'' && value[n-1] == '\'' || value[0] == '"' && value[n-1] == '"') {
			value = value[1 : n-1]
		}
		if _, twice := v[key]; twice || !plainValue.MatchString(value) {
			return "", false
		}
		v[key] = value
	}
	if c := v["channel"]; c != "" && c != "latest" || v["private"] != "" && v["private"] != "false" {
		return "", false
	}
	switch v["provider"] {
	case "generic":
		u, err := url.Parse(v["url"])
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", false
		}
		feed := strings.TrimRight(v["url"], "/") + "/latest-mac.yml"
		return feed, len(feed) <= maxURL
	case "github":
		if !githubName.MatchString(v["owner"]) || !githubName.MatchString(v["repo"]) || v["repo"] == ".." || v["owner"] == ".." {
			return "", false
		}
		return "https://github.com/" + v["owner"] + "/" + v["repo"] + "/releases/latest/download/latest-mac.yml", true
	}
	return "", false
}

// latestVersion reads the version of a latest-mac.yml: the one line that
// starts "version:" and holds plain numbers. A prerelease is not offered.
func latestVersion(data []byte) (string, bool) {
	found := ""
	for _, line := range strings.Split(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "version:")
		if !ok {
			continue
		}
		v := strings.Trim(strings.TrimSpace(rest), `'"`)
		if found != "" || !numbered.MatchString(v) {
			return "", false
		}
		found = v
	}
	return found, found != ""
}

// readAppUpdate reads Contents/Resources/app-update.yml without following a
// link, and gives the feed it names.
func readAppUpdate(contents *fsx.Dir) (string, bool) {
	res, err := contents.OpenDir("Resources")
	if err != nil {
		return "", false
	}
	defer res.Close()
	f, err := res.OpenFile("app-update.yml")
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAppUpdate+1))
	if err != nil {
		return "", false
	}
	return appUpdateFeed(data)
}

// electronFile is one entry of the list "files" of a latest-mac.yml.
type electronFile struct{ url, sum, size string }

// electronRelease reads the archive of a latest-mac.yml: a zip with its size
// and SHA-512. Like appUpdateFeed it is no YAML reader: it takes the flat list
// that electron-builder writes. feed is the address the app names. An address in
// the file is relative to it, not to where a redirect led. Nil when there is no
// such file, or when the release goes to a part of the people only.
func electronRelease(data []byte, feed string, arm64 bool) *Release {
	version, ok := latestVersion(data)
	if !ok {
		return nil
	}
	base, err := url.Parse(feed)
	if err != nil {
		return nil
	}
	var files []electronFile
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r ")
		if line != "" && line[0] != ' ' && line[0] != '-' {
			in = line == "files:"
			if strings.HasPrefix(line, "stagingPercentage:") && strings.TrimSpace(line[len("stagingPercentage:"):]) != "100" {
				return nil
			}
			continue
		}
		if !in {
			continue
		}
		part := strings.TrimLeft(line, " ")
		if rest, first := strings.CutPrefix(part, "- "); first {
			files = append(files, electronFile{})
			part = strings.TrimLeft(rest, " ")
		}
		key, value, ok := strings.Cut(part, ":")
		if !ok || len(files) == 0 {
			continue
		}
		f := &files[len(files)-1]
		value = strings.Trim(strings.TrimSpace(value), `'"`)
		switch key {
		case "url":
			f.url = value
		case "sha512":
			f.sum = value
		case "size":
			f.size = value
		}
	}
	// The name says "arm64" for Apple silicon. Without it the archive is for
	// Intel or for both; what is inside is looked at before an install.
	var own, other *Release
	for _, f := range files {
		size, err := strconv.ParseInt(f.size, 10, 64)
		sum, serr := base64.StdEncoding.DecodeString(f.sum)
		address := archive(f.url, base)
		if err != nil || size < 1 || size > MaxArchive || serr != nil || len(sum) != sha512.Size || archiveKind(address) != "zip" {
			continue
		}
		r := &Release{Version: version, Build: version, Archive: address, Length: size, SHA512: f.sum}
		switch {
		case strings.Contains(strings.ToLower(f.url), "arm64"):
			if arm64 && own == nil {
				own = r
			}
		case other == nil:
			other = r
		}
	}
	if own != nil {
		return own
	}
	return other
}
