// Package launchd holds the pure rules about launchctl that the root engine
// and the startup list share: which labels may be named in an argument list,
// and how the path of the plist a service was loaded from is found in the text
// of launchctl print. It runs nothing and reads nothing.
package launchd

import (
	"errors"
	"fmt"
	"strings"
)

// The label limits of a service that is asked about or acted on.
const (
	MaxLabel      = 200
	MinLabelParts = 3
)

func labelChar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return c == '.' || c == '-' || c == '_'
}

// ValidLabel is the check every launchctl call makes on its own, whoever
// calls: a label is not empty, has only letters, digits, dots, hyphens and
// underscores, does not begin with a hyphen, has at least three dot-separated
// parts and at most 200 bytes. An empty label would name the whole domain, and
// a word that begins with a hyphen can be read as an option.
func ValidLabel(label string) error {
	switch {
	case label == "":
		return errors.New("the label is empty")
	case len(label) > MaxLabel:
		return fmt.Errorf("the label is longer than %d bytes", MaxLabel)
	case label[0] == '-':
		return errors.New("the label begins with a hyphen")
	}
	for i := 0; i < len(label); i++ {
		if !labelChar(label[i]) {
			return errors.New("the label has a character that is not a letter, a digit, a dot, a hyphen or an underscore")
		}
	}
	parts := strings.Split(label, ".")
	for _, p := range parts {
		if p == "" {
			return errors.New("the label has an empty part")
		}
	}
	if len(parts) < MinLabelParts {
		return fmt.Errorf("the label has fewer than %d parts", MinLabelParts)
	}
	return nil
}

// ParsePrintPath finds the path of the plist a service was loaded from in the
// text of launchctl print. Only the line "path = ..." one level inside the
// service's own block counts, so a path deeper in the text, such as one of an
// endpoint, is never taken for it. It is not found when there is no such line,
// or more than one.
func ParsePrintPath(text string) (string, bool) {
	found, path := 0, ""
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") || strings.HasPrefix(line, "\t ") {
			continue
		}
		rest, ok := strings.CutPrefix(line, "\tpath = ")
		if !ok {
			continue
		}
		found++
		path = strings.TrimRight(rest, "\r ")
	}
	if found != 1 || path == "" {
		return "", false
	}
	return path, true
}
