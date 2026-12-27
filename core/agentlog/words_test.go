package agentlog

import (
	"context"
	"testing"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

// The words handed with the context reach the rules of a reader; without them
// the rules know what is in the code.
func TestWordsOfContext(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, bash("a", "cat ~/.newcloud/token")+bash("b", "cat ~/.aws/credentials"))
	read := func(ctx context.Context) []Action {
		b, err := NewClaude().Read(ctx, home, mainRel, Cursor{}, ActionsOnly)
		if err != nil || len(b.New) != 2 {
			t.Fatalf("%v %+v", err, b.New)
		}
		return b.New
	}
	if got := read(context.Background()); marked(got[0], look.SecretRead) || !marked(got[1], look.SecretRead) {
		t.Errorf("without words: %+v", got)
	}
	words := look.NewWords(&look.Extra{SecretPlaces: []look.SecretPlace{{At: ".newcloud", What: "the NewCloud token"}}})
	if got := read(WithWords(context.Background(), words)); !marked(got[0], look.SecretRead) || !marked(got[1], look.SecretRead) {
		t.Errorf("with words: %+v", got)
	}
}
