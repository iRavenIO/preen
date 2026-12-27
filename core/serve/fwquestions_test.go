package serve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// relayOps reads every op from the code: each constant named op... of this
// package.
func relayOps(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			v, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, name := range v.Names {
				rest, is := strings.CutPrefix(name.Name, "op")
				if !is || rest == "" || !unicode.IsUpper(rune(rest[0])) || i >= len(v.Values) {
					continue
				}
				if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					ops = append(ops, s)
				}
			}
			return true
		})
	}
	return ops
}

func TestInTheStateQuestionsOnlyTheQuestionsPass(t *testing.T) {
	ops := relayOps(t)
	found := map[string]bool{}
	for _, op := range ops {
		found[op] = true
	}
	// Every op with a reply is one the list holds.
	for op := range replyTypes {
		if !found[op] {
			t.Errorf("the list from the code misses %q", op)
		}
	}
	r := newRelay()
	r.state = helperQuestions
	var passed []string
	for _, op := range ops {
		if r.takes(op) {
			passed = append(passed, op)
		}
	}
	if len(ops) < 30 || strings.Join(passed, " ") != "net_cut net_uncut net_cuts agent_follow agent_events fw_asks fw_answer" {
		t.Errorf("of %d ops these pass: %v", len(ops), passed)
	}
}

func setHelper(t *testing.T, c *client, state string) {
	t.Helper()
	c.send(`{"type":"helper_state","request_id":"hs-` + state + `","state":"` + state + `","build":""}`)
	if e := c.until("helper_state"); e[len(e)-1].str("state") != state {
		t.Fatalf("%v", e)
	}
}

func TestQuestionsStateAsksTheHelperAndNothingElse(t *testing.T) {
	c, _ := fwServer(t)
	setHelper(t, c, "questions")

	call := askCall(t, c, asksLine, "fw_asks")
	fwAnswer(c, call, asksReply(true, askOne))
	if e := c.next(); e.str("type") != "fw_asks" || e["strict"] != true {
		t.Fatalf("%v", e)
	}
	call = askCall(t, c, `{"type":"fw_answer","request_id":"a","question":5,"answer":"allow"}`, "fw_answer")
	fwAnswer(c, call, []byte(`{"type":"ok"}`))
	if e := c.next(); e.str("type") != "fw_answered" {
		t.Fatalf("%v", e)
	}
	// Everything else: no helper, and nothing is asked of it.
	for _, line := range []string{
		`{"type":"fw_list","request_id":"l"}`,
		`{"type":"fw_enable","request_id":"e","on":true}`,
		`{"type":"fw_strict","request_id":"s","on":true}`,
		`{"type":"free","request_id":"f"}`,
	} {
		c.send(line)
		e := c.next()
		if e.str("type") == "root_call" {
			t.Errorf("%s reached the helper: %v", line, e)
			break
		}
	}
	c.finish()
}

func TestOpenCallsEndWhenOnlyTheQuestionsAreLeft(t *testing.T) {
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"l"}`)
	nextCall(t, c, "fw_list")
	c.send(`{"type":"helper_state","request_id":"hs2","state":"questions","build":""}`)
	var ended, told bool
	for !ended || !told {
		e := c.next()
		switch {
		case e.str("type") == "helper_state":
			told = true
		case e.str("request_id") == "l":
			ended = true
			if e.str("code") != codeFwNoHelper {
				t.Errorf("%v", e)
			}
		}
	}
	c.finish()
}
