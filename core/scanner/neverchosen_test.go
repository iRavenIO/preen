package scanner

import (
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

func TestNeverChosenAndWritableWords(t *testing.T) {
	for _, b := range []string{BlockedKept, BlockedServerCopy, BlockedProtected, BlockedNotAllowed} {
		if !neverChosen(b) {
			t.Error(b, "is counted in its group")
		}
	}
	for _, b := range []string{"", BlockedOwnerRunning, BlockedNeedsAdmin, BlockedPhotosBusy} {
		if neverChosen(b) {
			t.Error(b, "can be chosen by the person")
		}
	}
	if _, words := pluginRefusal(paths.RootVerdict{Reason: paths.RootReasonWritable}); words != blockedWordsWritable {
		t.Error(words)
	}
}
