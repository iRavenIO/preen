//go:build preentest

package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The requests of testdata/agentlog.in.jsonl over a written session file, with
// a clock that stands still. Run with -update to write the expected events.
func TestAgentLogRecordedStream(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.write(alSessionFile, alAnswer("msg_1", "claude-sonnet-5-5", alT0.Add(-50*time.Minute))+
		alAnswer("msg_2", "unlisted-model", alT0.Add(-40*time.Minute)))
	in, err := os.Open("testdata/agentlog.in.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var got strings.Builder
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "#"):
		case line == "$collect":
			st, _, err := e.s.agentLog(nil)
			if err == nil {
				_, err = st.Collect(context.Background())
			}
			if err != nil {
				t.Fatal(err)
			}
		default:
			// Each of these is answered by one event.
			b, _ := json.Marshal(e.ask(strings.ReplaceAll(line, "$HOME", e.home)))
			got.WriteString(strings.ReplaceAll(string(b), e.home, "$HOME") + "\n")
		}
	}
	e.done()
	const out = "testdata/agentlog.out.jsonl"
	if *update {
		if err := os.WriteFile(out, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}
