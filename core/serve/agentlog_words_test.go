package serve

import (
	"errors"
	"testing"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/agentlog/look"
)

// A file that is not taken gives no words, so the rules keep those of the code.
func TestAgentLogWordsOfAFile(t *testing.T) {
	load := func(err error) func(string) (agentcheck.Data, int64, error) {
		return func(string) (agentcheck.Data, int64, error) {
			return agentcheck.Data{Look: &look.Extra{Guards: []string{"shieldco"}}}, 1, err
		}
	}
	if w := wordsFrom(load(errors.New("bad signature")), "0.14.0"); w != nil {
		t.Error("words of a refused file")
	}
	if wordsFrom(load(nil), "0.14.0") == nil {
		t.Error("no words of a good file")
	}
}
