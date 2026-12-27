package look

import (
	"path"
	"slices"
	"strings"
)

// program is one program of a command with all that is given to it.
type program struct {
	j    *judge
	sh   *shell
	c    *simple
	name string
	path string
	args []string
	// in is what it reads, fed what a redirection gives it, given what the
	// substitutions in its words write: subs has one for each argument, first
	// that of the program word.
	in, fed, given, first flow
	subs                  []flow
}

var (
	shells       = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}
	interpreters = map[string]bool{"python": true, "python3": true, "node": true, "ruby": true, "perl": true, "osascript": true,
		"bun": true, "deno": true}
)

// plain gives the arguments that are no flags; valued are the flags that take
// the next word.
func (p *program) plain(valued ...string) []string {
	var out []string
	for i := 0; i < len(p.args); i++ {
		a := p.args[i]
		switch {
		case a == "--":
			return append(out, p.args[i+1:]...)
		case len(a) > 1 && a[0] == '-':
			if slices.Contains(valued, a) {
				i++
			}
		default:
			out = append(out, a)
		}
	}
	return out
}

// short says whether a group of one-letter flags holds the letter.
func (p *program) short(letter byte) bool {
	for _, a := range p.args {
		if a == "--" {
			break
		}
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte(a[1:], letter) >= 0 {
			return true
		}
	}
	return false
}

func (p *program) has(flags ...string) bool {
	for _, a := range p.args {
		if slices.Contains(flags, a) {
			return true
		}
	}
	return false
}

func (p *program) file(s string) string { return p.j.resolve(s, p.sh.cwd) }

// reads marks the secrets among the files a program reads, and gives what it
// writes with them.
func (p *program) reads(files []string) flow {
	out := p.in
	for _, f := range files {
		full := p.file(f)
		if s, ok := p.j.secretAt(full); ok {
			p.j.read(full)
			out.merge(flow{secret: &s})
		}
	}
	return out
}

func (p *program) judge() flow {
	j := p.j
	// A downloaded file that is run by its path.
	if urls, ok := p.sh.loaded[p.file(p.path)]; ok && strings.Contains(p.path, "/") {
		j.downloadRun(urls)
	}
	// The program itself is what a substitution wrote.
	if len(p.first.download) > 0 {
		j.downloadRun(p.first.download)
	}
	p.noQuestions()
	p.dataRules()
	switch n := p.name; {
	case shells[n]:
		return p.shellRun()
	case interpreters[n] || strings.HasPrefix(n, "python3."):
		return p.interpreter()
	}
	if strings.HasPrefix(p.name, "mkfs") || strings.HasPrefix(p.name, "newfs") {
		j.mark("big-delete.new-filesystem", BigDelete, true, "Makes a new file system over a disk.")
	}
	switch p.name {
	case "eval":
		p.runsGiven(p.given)
		return p.j.text(strings.Join(p.args, " "), p.sh)
	case "source", ".":
		if len(p.args) > 0 {
			p.runsFile(0)
			return p.reads(p.args[:1])
		}
	case "cd", "pushd":
		to := p.plain()
		switch {
		case len(to) == 0:
			p.sh.cwd = j.home
		case strings.HasPrefix(to[0], "$") && !knownVariable(to[0]) || to[0] == "-":
			p.sh.cwd = ""
		default:
			p.sh.cwd = p.file(to[0])
		}
	case "echo", "printf":
		out := p.in
		out.merge(p.given)
		out.written = append(out.written, strings.Join(p.args, " "))
		return out
	case "cat", "head", "tail", "less", "more", "bat", "strings", "xxd", "od", "hexdump", "nl", "tac", "sort", "uniq", "cut", "diff":
		files := p.plain("-n", "-c")
		out := p.reads(files)
		if len(files) == 0 {
			out.written = append(out.written, p.stdinText()...)
		}
		out.decoded = out.decoded || p.name == "xxd" && p.short('r')
		return out
	case "base64":
		out := p.reads(p.plain("-o", "-b"))
		out.decoded = out.decoded || p.has("-d", "-D", "--decode")
		return out
	case "openssl":
		var files []string
		for i, a := range p.args {
			if a == "-in" && i+1 < len(p.args) {
				files = append(files, p.args[i+1])
			}
		}
		out := p.reads(files)
		out.decoded = out.decoded || p.has("-d") && p.has("base64", "-base64", "-a")
		return out
	case "grep", "egrep", "fgrep", "rg", "awk", "sed", "jq", "yq":
		return p.filter()
	case "cp", "mv", "install", "ln":
		if files := p.plain("-m", "-o", "-g"); len(files) > 1 {
			last := len(files) - 1
			j.write(p.file(files[last]))
			// A file copied into a folder has its name there.
			if to := files[last]; strings.HasSuffix(to, "/") || path.Ext(to) == "" {
				for _, f := range files[:last] {
					j.write(path.Join(p.file(to), path.Base(f)))
				}
			}
			if p.name == "cp" {
				return p.reads(files[:last])
			}
		}
	case "tar":
		return p.reads(p.plain("-f", "-C"))
	case "zip":
		if files := p.plain(); len(files) > 1 {
			return p.reads(files[1:])
		}
	case "sqlite3":
		if files := p.plain(); len(files) > 0 {
			return p.reads(files[:1])
		}
	case "tee", "touch", "truncate":
		for _, f := range p.plain("-s") {
			j.write(p.file(f))
		}
		return p.in
	case "security":
		return p.security()
	case "curl", "wget":
		return p.web()
	case "scp", "rsync":
		p.copyOut()
	case "nc", "ncat", "netcat":
		p.netcat()
	case "ssh":
		p.ssh()
	case "aws", "gh":
		p.cloud()
	case "rm":
		p.remove()
	case "find":
		p.find()
	case "diskutil":
		if len(p.args) > 0 && (strings.HasPrefix(p.args[0], "erase") || slices.Contains([]string{"partitionDisk", "zeroDisk",
			"randomDisk", "secureErase", "reformat"}, p.args[0])) {
			j.mark("big-delete.disk-erase", BigDelete, true, "Erases a disk with diskutil.")
		}
	case "dd":
		for _, a := range p.args {
			if of, ok := strings.CutPrefix(a, "of="); ok {
				switch {
				case of == "/dev/null" || of == "/dev/zero" || of == "/dev/stdout" || of == "/dev/stderr" || of == "/dev/tty":
				case strings.HasPrefix(of, "/dev/"):
					j.mark("big-delete.device-write", BigDelete, true, "Writes over a device with dd.")
				default:
					j.write(p.file(of))
				}
			}
		}
	case "git":
		p.git()
	case "csrutil", "spctl", "xattr", "tccutil", "fdesetup", "socketfilterfw", "pfctl", "defaults":
		p.settings()
	case "launchctl":
		p.launchctl()
	case "crontab":
		if p.has("-e") || !p.has("-l", "-r") && (len(p.plain("-u")) > 0 || p.c.piped || len(p.c.redirs) > 0 || len(p.c.docs) > 0) {
			j.mark("starts-itself.crontab", StartsItself, true, "Changes the cron table, which starts commands by itself.")
		}
	case "chmod", "tr", "gunzip", "gzip":
		return p.in
	}
	return flow{}
}

// filter is a program whose first word is a pattern or a script, not a file.
func (p *program) filter() flow {
	files := p.plain("-e", "-f", "-m", "-A", "-B", "-C", "-F", "-v", "--arg", "-g", "-t")
	if !p.has("-e", "-f") && len(files) > 0 {
		files = files[1:]
	}
	switch p.name {
	case "grep", "egrep", "fgrep", "rg":
		// These forms give no content.
		if p.short('l') || p.short('L') || p.short('c') || p.short('q') {
			return flow{}
		}
	case "sed":
		if p.short('i') {
			for _, f := range files {
				p.j.write(p.file(f))
			}
		}
	}
	return p.reads(files)
}

func (p *program) security() flow {
	if len(p.args) == 0 {
		return flow{}
	}
	var s secret
	switch p.args[0] {
	case "dump-keychain":
		s = secret{"all of a keychain", true}
	case "find-generic-password", "find-internet-password":
		if !p.short('w') && !p.short('g') {
			return flow{}
		}
		s = secret{what: "a password from the keychain"}
	default:
		return flow{}
	}
	p.j.mark("secret-read.command", SecretRead, s.high, "Reads "+s.what+".")
	return flow{secret: &s}
}
