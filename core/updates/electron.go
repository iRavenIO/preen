package updates

// An app built with Electron names its feed in
// Contents/Resources/app-update.yml. Preen reads that file and the feed only to
// say that a newer version exists. Nothing signs the feed or the archive before
// it is opened, so Preen never downloads or installs it: the app's own updater
// does.

import (
	"io"
	"net/url"
	"regexp"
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
