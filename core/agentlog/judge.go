package agentlog

import (
	"context"
	"strings"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

// unjudged is what the rules read of an action: the whole command or path, as
// the file has it, before it is cut or masked. It lives only until the reader
// has judged the action.
type unjudged struct {
	texts []string
	// folder is that of the project, dir the one the command runs in when the
	// file says another.
	folder, dir string
}

type wordsKey struct{}

// WithWords gives the readers that are handed this context the words of the
// data file. Without them the rules know what is in the code.
func WithWords(ctx context.Context, w *look.Words) context.Context {
	return context.WithValue(ctx, wordsKey{}, w)
}

func wordsOf(ctx context.Context) *look.Words {
	w, _ := ctx.Value(wordsKey{}).(*look.Words)
	return w
}

// judge marks an action. home is that of the person.
func (a *Action) judge(home string, words *look.Words) {
	for _, t := range a.unjudged.texts {
		a.Look = look.Add(a.Look, look.Judge(look.Input{Agent: a.Agent, Kind: string(a.Kind), Tool: a.Tool, Text: t,
			Project: a.unjudged.folder, Dir: a.unjudged.dir, Home: home, Words: words})...)
	}
	a.Look = a.Look[:min(len(a.Look), look.MaxMarks)]
	a.unjudged = unjudged{}
}

// judged gives the text of a command for the rules. A command that is a list of
// words is quoted, so that one word stays one word.
func judged(given any, line string) string {
	list, ok := given.([]any)
	if !ok {
		return line
	}
	var words []string
	for _, x := range list[:min(len(list), MaxBlocks)] {
		s, _ := x.(string)
		s, _, _ = uncut(s)
		words = append(words, "'"+strings.ReplaceAll(s, "'", `'\''`)+"'")
	}
	return strings.Join(words, " ")
}
