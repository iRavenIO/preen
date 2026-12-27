package look

// Which files a command writes and names, as far as its words say. Package
// agentlog/hold asks, to find the files a session made with a command.

import (
	"path"
	"strings"
)

// Files gives the paths that a command writes by a redirection, tee, cp, mv,
// install, curl or wget, and every path it names. dir is the folder it starts
// in and home that of the person. A path whose folder is not known stays
// relative. A word with a variable or a pattern that is not known names no
// file. A text that cannot be taken apart gives nothing.
func Files(text, dir, home string) (written, named []string) {
	j := &judge{home: home}
	s, ok := j.split(text)
	if !ok {
		return nil, nil
	}
	f := &fileWalk{j: j, cwd: dir}
	f.script(s, 0)
	return f.written, f.named
}

type fileWalk struct {
	j              *judge
	cwd            string
	written, named []string
}

func (f *fileWalk) add(list *[]string, raw string) {
	if raw == "" || raw == "-" {
		return
	}
	p := f.j.resolve(raw, f.cwd)
	if p == "" || strings.ContainsAny(p, "$*?{[`") || strings.HasPrefix(p, "/dev/") {
		return
	}
	*list = append(*list, p)
}

func (f *fileWalk) write(raw string) {
	f.add(&f.written, raw)
	f.add(&f.named, raw)
}

func (f *fileWalk) script(s script, depth int) {
	if depth >= maxDepth {
		return
	}
	for _, c := range s {
		f.one(c, depth)
	}
}

func (f *fileWalk) one(c *simple, depth int) {
	for _, w := range c.words {
		for _, s := range w.subs {
			f.script(s, depth+1)
		}
	}
	for _, r := range c.redirs {
		switch r.op {
		case ">", ">>":
			f.write(r.to.s)
		case "<":
			f.add(&f.named, r.to.s)
		}
	}
	var words []string
	for _, w := range c.words {
		words = append(words, w.s)
	}
	i := 0
	for i < len(words) {
		if _, _, ok := assignment(words[i]); ok || shellWords[words[i]] {
			i++
			continue
		}
		flags, wrap := wrappers[path.Base(words[i])]
		if !wrap {
			break
		}
		for i++; i < len(words); i++ {
			if _, _, ok := assignment(words[i]); !ok && !strings.HasPrefix(words[i], "-") {
				break
			}
			if strings.Contains(flags, " "+words[i]+" ") {
				i++
			}
		}
	}
	if i >= len(words) {
		return
	}
	name, args := path.Base(words[i]), words[i+1:]
	var plain []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			plain = append(plain, a)
			f.add(&f.named, a)
		}
	}
	switch name {
	case "cd":
		switch {
		case len(args) == 0:
			f.cwd = f.j.home
		case len(plain) == 1 && (!strings.HasPrefix(plain[0], "$") || knownVariable(plain[0])) && (f.cwd != "" || path.IsAbs(plain[0]) || strings.HasPrefix(plain[0], "~")):
			f.cwd = f.j.resolve(plain[0], f.cwd)
		default:
			f.cwd = ""
		}
	case "tee":
		for _, a := range plain {
			f.write(a)
		}
	case "cp", "mv", "install":
		if len(plain) < 2 {
			return
		}
		to := plain[len(plain)-1]
		f.write(to)
		// A file copied into a folder has its name there.
		for _, from := range plain[:len(plain)-1] {
			f.write(path.Join(to, path.Base(from)))
		}
	case "curl", "wget":
		f.download(name, args)
	case "sh", "bash", "zsh":
		for k, a := range args {
			if a == "-c" || a == "-lc" {
				if k+1 < len(args) {
					if s, ok := f.j.split(args[k+1]); ok {
						f.script(s, depth+1)
					}
				}
				break
			}
		}
	}
}

func (f *fileWalk) download(name string, args []string) {
	short, long := "-o", "--output"
	if name == "wget" {
		short, long = "-O", "--output-document"
	}
	said, remote := false, name == "wget"
	var addresses []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == short || a == long:
			if i+1 < len(args) {
				f.write(args[i+1])
				said = true
				i++
			}
		case strings.HasPrefix(a, long+"="):
			f.write(a[len(long)+1:])
			said = true
		case strings.HasPrefix(a, short) && len(a) > 2 && a[1] != '-':
			f.write(a[2:])
			said = true
		case name == "curl" && (a == "-O" || a == "--remote-name"):
			remote = true
		case strings.Contains(a, "://"):
			addresses = append(addresses, a)
		}
	}
	if !remote || said && name == "wget" {
		return
	}
	for _, u := range addresses {
		_, rest, _ := strings.Cut(u, "://")
		rest, _, _ = strings.Cut(rest, "?")
		if k := strings.LastIndexByte(rest, '/'); k >= 0 {
			f.write(rest[k+1:])
		}
	}
}
