//go:build preentest

package main

import (
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
)

func TestDownloadsNotesHaveWords(t *testing.T) {
	for _, reason := range []string{scanner.ReasonHidden, scanner.ReasonCloudFolder, scanner.ReasonPhotosLibrary,
		scanner.ReasonUnreadable, scanner.ReasonProtected, scanner.ReasonOtherDevice, scanner.ReasonNoAccess} {
		text, ok := filesNoteText(scanner.RuleNote{RuleID: scanner.RuleDownloads, Path: "/h/Downloads", Reason: reason, Detail: "a detail"})
		if !ok || !strings.HasPrefix(text, "/h/Downloads") && text != "a detail" {
			t.Errorf("%s: %q, %v", reason, text, ok)
		}
	}
}
