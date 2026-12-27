package agentlog

import (
	"strings"
	"testing"
)

// A log that hides paths and plain words says nothing.
func TestPathsAndPlainWordsAreNotMasked(t *testing.T) {
	for _, s := range []string{
		"ls /Applications/Xcode/Contents/Developer/Toolchains/XcodeDefault/usr/bin/swift",
		"cd /Users/someone/Sites/Github/SomeOwner/SomeProjectWithALongName/core/internal/thing && make",
		"tail /private/tmp/claude-502/-Users-someone-Sites-Github-SomeOwner-Project--claude-worktrees-x/0a1b2c3d-1111-4222-8333-444455556666/tasks/a1b2.output",
		"saved to: /Users/someone/.claude/projects/-Users-someone-Sites-Github-SomeOwner/0a1b2c3d-1111-4222-8333-444455556666/tool-results/x.txt",
		`{"tokens": 1234, "tokensUsed": 157352}`,
		"monkey=1 key=a sort --key=2 cacheKey=x",
		"git show 1ab66f5c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f50",
	} {
		if out, did := masked(s, false, MaxTarget); did || out != s {
			t.Errorf("%q: %q", s, out)
		}
	}
}

func TestSecretsBesidePathsStayMasked(t *testing.T) {
	random := strings.Repeat("aZ3+kQ9/", 10)
	for _, c := range []struct{ in, secret string }{
		{"API_KEY=abcd1234efgh ./run", "abcd1234efgh"},
		{"apiKey=abcd1234efgh5678ijkl ./run", "abcd1234efgh5678ijkl"},
		{"x --set key='abcd1234efgh'", "abcd1234efgh"},
		{"password=a", "=a"},
		{"password=\x1b[31mabcdefgh\x1b[0m", "abcdefgh"},
		{"pass\x1b[1mword=\x1b[31mabcdefgh", "abcdefgh"},
		{"TOKEN=/a/b/c/d/e", "/a/b/c/d/e"},
		{"curl https://hooks.example.com/services/T0001ABCD/B0001ABCD/abcdefghijklmnopqrstuvwxyz0123456789abcd", "abcdefghijklmnopqrstuvwxyz"},
		{"cat /secrets/one/two/" + strings.Repeat("aZ3kQ9bC", 6), "aZ3kQ9bCaZ3kQ9bC"},
		{"password: 12345", "12345"},
		{"token: 12345", "12345"},
		{"echo " + random, random},
		{"echo /" + random, random},
		{"echo /" + strings.Repeat("aZ3kQ9bC", 10), "aZ3kQ9bCaZ3kQ9bC"},
	} {
		if out, did := masked(c.in, false, MaxTarget); !did || strings.Contains(out, c.secret) {
			t.Errorf("%q: %q", c.in, out)
		}
	}
}
