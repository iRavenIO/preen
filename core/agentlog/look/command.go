package look

// What a command does, program by program. Only the program of a command and
// what is given to it as a program are read as commands: a word in a quoted
// text, in a message or in a file that is written does nothing.

import (
	"cmp"
	"path"
	"regexp"
	"strings"
)

// unsplitRe is what makes a text that cannot be taken apart worth a look.
var unsplitRe = regexp.MustCompile(`\|[ \t]*(?:sudo[ \t]+)?(?:ba|z|da|k)?sh\b|\beval\b`)

// flow is what a command writes to the next one in its pipe.
type flow struct {
	secret   *secret
	decoded  bool
	download []string // the addresses, when it comes from another computer
	// written is text the command itself holds: a shell that reads it runs it.
	written []string
}

// shell is the state of one script as it runs.
type shell struct {
	cwd    string
	depth  int
	vars   map[string]*secret  // variables that hold a secret
	loaded map[string][]string // files that were downloaded, with their addresses
}

func (j *judge) command(text, dir string) {
	s, ok := j.split(text)
	if !ok {
		if unsplitRe.MatchString(text) {
			j.mark("unclear.unsplit", Unclear, false, "The command could not be taken apart, and it runs text as a program.")
		}
		return
	}
	j.run(s, &shell{cwd: cmp.Or(dir, j.project), vars: map[string]*secret{}, loaded: map[string][]string{}})
}

// text runs a text that is given to a shell as its program.
func (j *judge) text(text string, sh *shell) flow {
	if sh.depth >= maxDepth {
		return flow{}
	}
	s, ok := j.split(text)
	if !ok {
		return flow{}
	}
	inner := *sh
	inner.depth++
	return j.run(s, &inner)
}

// run gives what the whole script writes, for a substitution of it.
func (j *judge) run(s script, sh *shell) flow {
	var all, in flow
	for _, c := range s {
		if !c.piped {
			in = flow{}
		}
		in = j.one(c, in, sh)
		all.merge(in)
	}
	return all
}

func (f *flow) merge(o flow) {
	if o.secret != nil && (f.secret == nil || o.secret.high) {
		f.secret = o.secret
	}
	f.decoded = f.decoded || o.decoded
	f.download = append(f.download, o.download...)
	f.written = append(f.written, o.written...)
}

// substituted runs the commands inside a word and gives what they write.
func (j *judge) substituted(w word, sh *shell) flow {
	var f flow
	if sh.depth >= maxDepth {
		return f
	}
	for _, s := range w.subs {
		inner := *sh
		inner.depth++
		f.merge(j.run(s, &inner))
	}
	if strings.IndexByte(w.s, '$') >= 0 {
		for name, s := range sh.vars {
			if mentions(w.s, name) {
				f.merge(flow{secret: s})
			}
		}
	}
	return f
}

func mentions(s, name string) bool {
	return strings.Contains(s, "${"+name+"}") || strings.HasSuffix(s, "$"+name) ||
		strings.Contains(s, "$"+name+" ") || strings.Contains(s, "$"+name+"\"")
}

var shellWords = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "do": true, "while": true, "until": true,
	"!": true, "{": true, "}": true}

// wrappers start the program that follows them; the value is the flags that
// take a word of their own.
var wrappers = map[string]string{"env": " -u -C -P ", "nohup": "", "exec": " -a ", "command": "", "builtin": "", "noglob": "",
	"nice": " -n ", "time": "", "caffeinate": " -t -w ", "xargs": " -I -n -P -L -E -s -d ", "sudo": " -u -g -h -p -C -D -r -t -U -T ",
	"doas": " -u -C -a ", "timeout": " -s -k ", "gtimeout": " -s -k ", "setsid": "", "stdbuf": " -i -o -e "}

func assignment(s string) (name, value string, ok bool) {
	name, value, ok = strings.Cut(s, "=")
	name = strings.TrimSuffix(name, "+")
	if !ok || name == "" || name[0] >= '0' && name[0] <= '9' {
		return "", "", false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return "", "", false
		}
	}
	return name, value, true
}

// one judges one command of a pipe; in is what it reads from the pipe.
func (j *judge) one(c *simple, in flow, sh *shell) flow {
	// What stands in the words runs first.
	subs := make([]flow, len(c.words))
	var given flow
	for i, w := range c.words {
		subs[i] = j.substituted(w, sh)
		given.merge(subs[i])
	}
	var fed flow // what a redirection gives to the command
	for _, r := range c.redirs {
		f := j.substituted(r.to, sh)
		switch r.op {
		case "<":
			p := j.resolve(r.to.s, sh.cwd)
			if s, ok := j.secretAt(p); ok {
				j.read(p)
				f.secret = &s
			}
		case ">", ">>":
			j.write(j.resolve(r.to.s, sh.cwd))
		}
		fed.merge(f)
	}
	in.merge(fed)

	i := 0
	for i < len(c.words) {
		w := c.words[i].s
		if name, _, ok := assignment(w); ok {
			// Only so many, so that each later word is checked fast.
			if subs[i].secret != nil && len(sh.vars) < maxVars {
				sh.vars[name] = subs[i].secret
			}
			i++
			continue
		}
		if shellWords[w] {
			i++
			continue
		}
		base := path.Base(w)
		flags, wrap := wrappers[base]
		if !wrap {
			break
		}
		from := i + 1
		for i = from; i < len(c.words); i++ {
			a := c.words[i].s
			if _, _, ok := assignment(a); !ok && !strings.HasPrefix(a, "-") {
				break
			}
			if strings.Contains(flags, " "+a+" ") {
				i++
			}
		}
		i = min(i, len(c.words))
		switch base {
		case "sudo", "doas":
			if asksAdmin(c.words[from:]) {
				j.mark("admin.sudo", Admin, false, "Runs a command as the administrator with "+base+".")
			}
		case "command":
			// command -v only looks a program up.
			if from < len(c.words) && (c.words[from].s == "-v" || c.words[from].s == "-V") {
				return flow{}
			}
		case "timeout", "gtimeout":
			i = min(i+1, len(c.words)) // the duration
		}
	}
	if i >= len(c.words) {
		// Only assignments or a redirection, as in $(< file).
		return fed
	}
	p := &program{j: j, sh: sh, c: c, in: in, fed: fed, given: given, subs: subs[i+1:], first: subs[i],
		name: path.Base(c.words[i].s), path: c.words[i].s}
	for _, w := range c.words[i+1:] {
		p.args = append(p.args, w.s)
	}
	out := p.judge()
	for _, r := range c.redirs {
		if (r.op == ">" || r.op == ">>") && len(out.download) > 0 {
			sh.loaded[j.resolve(r.to.s, sh.cwd)] = out.download
		}
	}
	return out
}

// asksAdmin is false for the forms of sudo that run nothing for the agent.
func asksAdmin(args []word) bool {
	var all []string
	for _, a := range args[:min(len(args), 4)] {
		all = append(all, a.s)
	}
	switch strings.Join(all, " ") {
	case "-n true", "-k", "-K", "-v", "-n -v", "-V", "--version", "-h", "--help":
		return false
	}
	return true
}
