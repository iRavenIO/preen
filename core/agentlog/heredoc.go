package agentlog

import (
	"regexp"
	"strings"
)

// hereStart is the start of a here-document: <<WORD, <<-WORD, <<'WORD' or <<"WORD".
// The byte before it is read too, so that <<< is not taken for one.
var hereStart = regexp.MustCompile(`(?:^|[^<])<<(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n]+)"|\\?([A-Za-z0-9_.-]+))`)

// withoutHereDocs leaves out the bodies of the here-documents of a command: they
// are most often the content of a file that the command writes, and the content of
// files is not recorded. The first line, with what the command does, stays. A
// body without its end runs to the end of the command.
func withoutHereDocs(cmd string) string {
	if !strings.Contains(cmd, "<<") {
		return cmd
	}
	type doc struct {
		word string
		tabs bool
	}
	var out []string
	var wait []doc
	for _, l := range strings.Split(cmd, "\n") {
		if len(wait) > 0 {
			end := strings.TrimSuffix(l, "\r")
			if wait[0].tabs {
				end = strings.TrimLeft(end, "\t")
			}
			if end == wait[0].word {
				wait = wait[1:]
				out = append(out, l)
			}
			continue
		}
		out = append(out, l)
		for _, m := range hereStart.FindAllStringSubmatch(l, -1) {
			wait = append(wait, doc{word: m[2] + m[3] + m[4], tabs: m[1] != ""})
		}
		if len(wait) > 0 {
			out = append(out, "…")
		}
	}
	return strings.Join(out, "\n")
}
