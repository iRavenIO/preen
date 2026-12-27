package seen

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/agentlog"
)

const (
	maxLine = 4 << 10
	// cutTail is dropped from an argument that was cut while it was read: a
	// secret cut there may no longer look like one.
	cutTail    = 1 << 10
	maskedMark = "…(masked)"
)

var (
	// assignment is an argument of the form NAME=value.
	assignment = regexp.MustCompile(`(?s)^([A-Za-z_][A-Za-z0-9_]*)=.`)
	secretName = regexp.MustCompile(`(?i)key|token|secret|passw|passphrase|pwd|credential|auth|cookie|dsn`)
	bare       = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	// sessionID is a UUID, or an id of opencode.
	sessionID = regexp.MustCompile(`^(?:[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|ses_[A-Za-z0-9]{8,60})$`)
)

// sessionFlags are what the agents take a session id after.
var sessionFlags = []string{"--resume", "-r", "--session-id", "--session", "-s", "resume"}

const maxSessionIDs = 4

func sessionIDs(args []string) (out []string) {
	for i := 1; i < len(args) && len(out) < maxSessionIDs; i++ {
		flag, v, joined := strings.Cut(args[i], "=")
		if !joined {
			flag, v = args[i-1], args[i]
		}
		if slices.Contains(sessionFlags, flag) && sessionID.MatchString(v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// line makes one line for a person out of the arguments. Every argument is
// masked whole, then quoted as a shell needs, and the line is cut last.
// readCut says that the last argument may be only a part.
func line(args []string, readCut bool) (out string, masked, cut bool) {
	var b strings.Builder
	for i, a := range args {
		if readCut && i == len(args)-1 {
			a = head(a, len(a)-cutTail)
		}
		// In an argument that is a path, '/' ends a run, so that a long path is
		// not taken for a key.
		m, did := agentlog.Mask(a, strings.HasPrefix(a, "/"))
		// An assignment with a secret name is masked however the value looks.
		// It is also what an environment entry looks like, see procs.Args.
		if n := assignment.FindStringSubmatch(a); n != nil && secretName.MatchString(n[1]) {
			m, did = n[1]+"="+maskedMark, true
		} else if i > 0 && spans(args[0], args[i-1], a) {
			m, did = maskedMark, true
		}
		masked = masked || did
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(quote(m))
		if b.Len() > maxLine {
			break
		}
	}
	s := b.String()
	if len(s) <= maxLine {
		return s, masked, readCut
	}
	return head(s, maxLine-len("…")) + "…", masked, true
}

// head is at most n bytes of s, cut on a rune.
func head(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// spans says whether the masks find a secret in a only when they see what
// stands before it, as in "--token abc". first is the program's own name,
// which some forms need ("mysql -p secret").
func spans(first, prev, a string) bool {
	before := quote(prev)
	if first != prev {
		before = quote(filepath.Base(first)) + " " + before
	}
	whole, _ := agentlog.Mask(before+" "+quote(a), false)
	left, _ := agentlog.Mask(before, false)
	right, _ := agentlog.Mask(quote(a), false)
	return whole != left+" "+right
}

func quote(s string) string {
	if bare.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
