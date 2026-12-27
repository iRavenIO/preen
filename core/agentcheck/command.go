package agentcheck

// Splits the command of a job into words, so that the program it starts can be
// told from a word that only stands beside it. Nothing is run or expanded.

import (
	"path"
	"slices"
	"strings"
)

const (
	maxCommandBytes = 64 << 10
	maxCommandWords = 4096
	maxShellDepth   = 3
)

// word is one word of a command and the place it has in the command text.
type word struct {
	s          string
	start, end int
}

// splitCommand returns the simple commands of a shell text. ok is false when
// the text cannot be split: an open quote, or too long.
func splitCommand(text string) (cmds [][]word, ok bool) {
	if len(text) > maxCommandBytes {
		return nil, false
	}
	var cur []word
	var buf []byte
	in, start, words := false, 0, 0
	end := func(i int) {
		if in {
			cur = append(cur, word{string(buf), start, i})
			buf, in = buf[:0], false
			words++
		}
	}
	next := func(i int) {
		end(i)
		if len(cur) > 0 {
			cmds, cur = append(cmds, cur), nil
		}
	}
	begin := func(i int) {
		if !in {
			in, start = true, i
		}
	}
	for i := 0; i < len(text); i++ {
		if words > maxCommandWords {
			return nil, false
		}
		switch c := text[i]; c {
		case ' ', '\t', '\r', '<', '>':
			end(i)
		case '\n', ';', '|', '(', ')', '`':
			next(i)
		case '&':
			// 2>&1 and &>file are redirections, not the end of a command.
			if i > 0 && text[i-1] == '>' || i+1 < len(text) && text[i+1] == '>' {
				end(i)
				continue
			}
			next(i)
		case '$':
			if i+1 < len(text) && text[i+1] == '(' {
				next(i)
				i++
				continue
			}
			begin(i)
			buf = append(buf, c)
		case '#':
			if in {
				buf = append(buf, c)
				continue
			}
			for i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
		case '\\':
			if i+1 >= len(text) {
				return nil, false
			}
			i++
			if text[i] != '\n' {
				begin(i - 1)
				buf = append(buf, text[i])
			}
		case '\'':
			j := strings.IndexByte(text[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			begin(i)
			buf = append(buf, text[i+1:i+1+j]...)
			i += j + 1
		case '"':
			begin(i)
			closed := false
			for i++; i < len(text); i++ {
				if text[i] == '"' {
					closed = true
					break
				}
				if text[i] == '\\' && i+1 < len(text) && strings.IndexByte("\"\\$`\n", text[i+1]) >= 0 {
					i++
					if text[i] == '\n' {
						continue
					}
				}
				buf = append(buf, text[i])
			}
			if !closed {
				return nil, false
			}
		default:
			begin(i)
			buf = append(buf, c)
		}
	}
	next(len(text))
	return cmds, true
}

// quoteArgs writes a list of arguments as one shell text that splits back into
// the same words.
func quoteArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\r\n;&|<>()`\\\"'#$*?") && !plainVariable(a) {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// plainVariable is a path below a variable, such as $HOME/bin/x.
func plainVariable(a string) bool {
	return strings.HasPrefix(a, "$") && !strings.ContainsAny(a, " \t\r\n;&|<>()`\\\"'#*?")
}

// started is what a command starts.
type started struct {
	agent  string // the first program name of the data file that is started
	script bool   // a script is started by its path
	// temps are the places in the text of programs run from a temporary or
	// download folder.
	temps [][2]int
	// loads are the places where a variable makes a program load other code.
	loads [][2]int
	// unsplit says that the command, or a script given to a shell in it, could
	// not be split, so what it starts is not known.
	unsplit bool
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}

var interpreters = map[string]bool{"python": true, "python3": true, "node": true, "ruby": true, "perl": true, "osascript": true, "bun": true, "deno": true}

var scriptExts = map[string]bool{".sh": true, ".bash": true, ".zsh": true, ".py": true, ".rb": true, ".pl": true, ".js": true,
	".mjs": true, ".ts": true, ".command": true, ".scpt": true, ".applescript": true}

// wrappers start the program that follows them; the value is the flags that
// take a word of their own.
var wrappers = map[string]string{"env": " -u -C -P ", "nohup": "", "exec": " -a ", "command": "", "nice": " -n ", "time": "",
	"caffeinate": " -t -w ", "xargs": " -I -n -P -L -E -s ", "sudo": " -u -g -h -p ", "timeout": " -s -k ", "setsid": "", "sshpass": " -p -f -P ",
	"arch": " -arch -e -d "}

var shellWords = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "do": true, "while": true, "until": true, "!": true, "{": true}

func isAssignment(s string) bool {
	i := strings.IndexByte(s, '=')
	if i <= 0 {
		return false
	}
	for j := 0; j < i; j++ {
		if c := s[j]; !(isWord(c) && (j > 0 || !isDigit(c))) {
			return false
		}
	}
	return true
}

// judgeCommand says what a command starts. A text that cannot be split starts
// nothing that can be named.
func judgeCommand(text, home string, programs []string) started {
	return judgeIn(text, home, programs, false)
}

// hiddenFolder says whether a path goes through a folder whose name starts
// with a dot.
func hiddenFolder(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if len(seg) > 1 && seg[0] == '.' && seg != ".." {
			return true
		}
	}
	return false
}

func relative(p string) bool {
	return p != "" && p[0] != '/' && p[0] != '~' && p[0] != '$'
}

// variable judges an assignment that changes what a program runs or loads:
// loads says that other code is loaded first, temp that it comes from a
// temporary folder or a shell from a hidden one.
func variable(s, home string) (loads, temp bool) {
	name, v, _ := strings.Cut(s, "=")
	switch name {
	case "BASH_ENV", "ZDOTDIR", "DYLD_INSERT_LIBRARIES":
		return v != "", false
	case "ENV": // often a word such as production
		return v != "" && !relative(v), false
	case "SHELL":
		return false, tempPath(v, home) || hiddenFolder(v)
	case "PATH":
		for _, p := range strings.Split(v, ":") {
			if tempPath(p, home) {
				return false, true
			}
		}
	}
	return false, false
}

// judgeIn is judgeCommand for a command that starts in a folder; inDir says
// that the folder is temporary or hidden.
func judgeIn(text, home string, programs []string, inDir bool) started {
	var r started
	names := map[string]bool{}
	for _, p := range programs {
		names[strings.ToLower(p)] = true
	}
	cmds, ok := splitCommand(text)
	if !ok {
		r.unsplit = true
		return r
	}
	var walk func(cmds [][]word, depth int, outer *word)
	walk = func(cmds [][]word, depth int, outer *word) {
		inTemp := inDir // after a cd into a temporary folder
		for _, c := range cmds {
			at := func(w word) [2]int {
				if outer != nil {
					w = *outer
				}
				return [2]int{w.start, w.end}
			}
			agent := func(name string) {
				if b := strings.ToLower(path.Base(name)); r.agent == "" && names[b] {
					r.agent = b
				}
			}
			assigned := func(w word) {
				loads, temp := variable(w.s, home)
				if loads {
					r.loads = append(r.loads, at(w))
				}
				if temp {
					r.temps = append(r.temps, at(w))
				}
			}
			script := func(w word) {
				if tempPath(w.s, home) || inTemp && relative(w.s) {
					r.temps = append(r.temps, at(w))
				}
			}
			run := func(w word) {
				if tempPath(w.s, home) || inTemp && strings.HasPrefix(w.s, "./") {
					r.temps = append(r.temps, at(w))
				}
			}
			i := 0
			for i < len(c) {
				w := c[i].s
				if isAssignment(w) {
					assigned(c[i])
				}
				if isAssignment(w) || shellWords[w] {
					i++
					continue
				}
				flags, wrap := wrappers[path.Base(w)]
				if !wrap {
					break
				}
				run(c[i])
				agent(w) // a list may name a wrapper
				base := path.Base(w)
				for i++; i < len(c) && (strings.HasPrefix(c[i].s, "-") || isAssignment(c[i].s)); i++ {
					if base == "env" && c[i].s == "-S" && i+1 < len(c) && depth < maxShellDepth {
						if in, ok := splitCommand(c[i+1].s); ok {
							walk(in, depth+1, &c[i+1])
						} else {
							r.unsplit = true
						}
					}
					if isAssignment(c[i].s) {
						assigned(c[i])
					}
					if strings.Contains(flags, " "+c[i].s+" ") {
						i++
					}
				}
				if base == "timeout" {
					i++ // the duration
				}
			}
			if i >= len(c) {
				continue
			}
			prog, args := c[i], c[i+1:]
			base := path.Base(prog.s)
			agent(prog.s)
			run(prog)
			if strings.Contains(prog.s, "/") && scriptExts[strings.ToLower(path.Ext(prog.s))] {
				r.script = true
			}
			switch {
			case base == "cd":
				if len(args) > 0 && !relative(args[0].s) {
					inTemp = tempPath(args[0].s, home)
				}
			case base == "export":
				for _, a := range args {
					if isAssignment(a.s) {
						assigned(a)
					}
				}
			case base == "which":
				// $(which claude) starts what it finds.
				before := strings.TrimRight(text[:c[0].start], " \t\"")
				if outer == nil && len(args) > 0 && (strings.HasSuffix(before, "$(") || strings.HasSuffix(before, "`")) {
					agent(args[0].s)
				}
			case base == "tmux" || base == "screen":
				if rest := muxCommand(base, args); len(rest) > 0 && depth < maxShellDepth {
					if len(rest) == 1 && strings.ContainsAny(rest[0].s, " \n") {
						if in, ok := splitCommand(rest[0].s); ok {
							walk(in, depth+1, &rest[0])
						} else {
							r.unsplit = true
						}
					} else {
						walk([][]word{rest}, depth+1, outer)
					}
				}
			case base == "source" || base == ".":
				if len(args) > 0 {
					r.script = true
					script(args[0])
				}
			case shells[base] || interpreters[base]:
				for j, a := range args {
					if !strings.HasPrefix(a.s, "-") {
						r.script = true
						script(a)
						break
					}
					inline := a.s == "-e" || a.s == "-m" || a.s == "-c"
					if shells[base] && !strings.HasPrefix(a.s, "--") && strings.Contains(a.s, "c") {
						inline = true
						if j+1 < len(args) && depth < maxShellDepth {
							if in, ok := splitCommand(args[j+1].s); ok {
								walk(in, depth+1, &args[j+1])
							} else {
								r.unsplit = true
							}
						}
					}
					if inline {
						break
					}
				}
			}
			argv := []string{prog.s}
			for _, a := range args {
				argv = append(argv, a.s)
			}
			for _, p := range runnerPackages(argv) {
				if j := strings.LastIndexByte(p, '@'); j > 0 {
					p = p[:j]
				}
				agent(p)
			}
		}
	}
	walk(cmds, 0, nil)
	return r
}

// muxCommand is the command that tmux or screen is told to start.
func muxCommand(base string, args []word) []word {
	values := "scnxytFefLSTh"
	if base == "screen" {
		values = "cSsht"
	}
	i := 0
	flags := func() {
		for ; i < len(args) && len(args[i].s) > 1 && args[i].s[0] == '-'; i++ {
			if strings.IndexByte(values, args[i].s[len(args[i].s)-1]) >= 0 {
				i++
			}
		}
	}
	flags()
	if base == "tmux" {
		if i >= len(args) {
			return nil
		}
		switch args[i].s {
		case "new", "new-session", "neww", "new-window", "run", "run-shell", "respawn-pane", "respawn-window", "splitw", "split-window":
			i++
			flags()
		default:
			return nil
		}
	}
	if i >= len(args) {
		return nil
	}
	return args[i:]
}

// passwordAfterP says whether w is a program whose -p takes a password.
func passwordAfterP(w word) bool {
	switch b := strings.ToLower(path.Base(w.s)); b {
	case "sshpass", "mysql", "mysqldump", "mysqladmin", "mariadb", "mariadb-dump":
		return true
	}
	return false
}

// commandSpans are the secrets of a command that show only by the place of a
// word, such as the value after --password. The secrets known by their form are
// found by the check of the text.
func commandSpans(text string) [][2]int {
	cmds, ok := splitCommand(text)
	if !ok {
		// The words are not known, so none is shown.
		return [][2]int{{0, len(text)}}
	}
	var out [][2]int
	var walk func(cmds [][]word, depth int, outer *word)
	walk = func(cmds [][]word, depth int, outer *word) {
		for _, c := range cmds {
			d := &doc{text: text}
			nodes := make([]*node, len(c))
			for i, w := range c {
				n := &node{kind: 's', s: w.s, start: w.start, end: w.end}
				if outer != nil {
					n.start, n.end = outer.start, outer.end
				}
				n.esc = outer != nil || w.end > len(text) || text[w.start:w.end] != w.s
				nodes[i] = n
			}
			// For most programs -p is not a password: an agent takes its
			// prompt after it, which must stay readable.
			if !slices.ContainsFunc(c, passwordAfterP) {
				for i, w := range c {
					if w.s == "-p" {
						nodes[i].s = "-P"
					}
				}
			}
			d.maskArgs(nodes)
			for i, w := range c {
				if isAssignment(w.s) {
					if j := strings.IndexByte(w.s, '='); secretIdent(w.s[:j]) {
						d.maskSub(nodes[i], j+1, len(w.s))
					}
				}
				// A script given as one word is split again.
				if depth < maxShellDepth && strings.ContainsAny(w.s, " \n") {
					if in, ok := splitCommand(w.s); ok {
						at := w
						if outer != nil {
							at = *outer
						}
						walk(in, depth+1, &at)
					}
				}
			}
			for _, s := range d.spans {
				out = append(out, [2]int{s.s, s.e})
			}
		}
	}
	walk(cmds, 0, nil)
	return out
}
