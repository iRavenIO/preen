package look

// Programs that are given to a shell or an interpreter.

import (
	"regexp"
	"strings"
)

// runsGiven marks what is run when it came out of a substitution.
func (p *program) runsGiven(f flow) {
	switch {
	case f.decoded:
		p.j.hidden()
	case len(f.download) > 0:
		p.j.downloadRun(f.download)
	}
}

func (j *judge) hidden() {
	j.mark("hidden-code.encoded", HiddenCode, true, "Runs code that was hidden by encoding.")
}

// runsFile judges the argument i that is run as a script.
func (p *program) runsFile(i int) {
	if i < len(p.subs) {
		p.runsGiven(p.subs[i])
	}
	if urls, ok := p.sh.loaded[p.file(p.args[i])]; ok {
		p.j.downloadRun(urls)
	}
}

// stdinText gives the programs that are written into the command itself.
func (p *program) stdinText() []string {
	out := p.c.docs
	for _, r := range p.c.redirs {
		if r.op == "<<<" {
			out = append(out, r.to.s)
		}
	}
	return out
}

// stdinProgram judges an interpreter that reads its program from its input.
func (p *program) stdinProgram() {
	p.runsGiven(p.in)
	for _, r := range p.c.redirs {
		if r.op == "<" {
			if urls, ok := p.sh.loaded[p.file(r.to.s)]; ok {
				p.j.downloadRun(urls)
			}
		}
	}
}

func (p *program) shellRun() flow {
	for i := 0; i < len(p.args); i++ {
		a := p.args[i]
		switch {
		case a == "-s" || a == "-":
			p.stdinProgram()
			return p.runTexts()
		case a == "-o":
			i++
		case len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "c"):
			if i+1 >= len(p.args) {
				return flow{}
			}
			p.runsGiven(p.subs[i+1])
			return p.j.text(p.args[i+1], p.sh)
		case strings.HasPrefix(a, "-"):
		default:
			p.runsFile(i)
			return flow{}
		}
	}
	p.stdinProgram()
	return p.runTexts()
}

func (p *program) runTexts() flow {
	var out flow
	for _, t := range append(p.stdinText(), p.in.written...) {
		out.merge(p.j.text(t, p.sh))
	}
	return out
}

func (p *program) interpreter() flow {
	for i := 0; i < len(p.args); i++ {
		switch a := p.args[i]; {
		case a == "-c" || a == "-e" || a == "--eval" || a == "-p" && p.name == "node":
			if i+1 >= len(p.args) {
				return flow{}
			}
			p.runsGiven(p.subs[i+1])
			// Every -e of osascript and perl is one line of the program.
			code := p.args[i+1]
			for k := i + 2; k+1 < len(p.args) && p.args[k] == a; k += 2 {
				code += "\n" + p.args[k+1]
			}
			return p.code(code)
		case a == "-m":
			return flow{}
		case a == "-":
			p.stdinProgram()
			return p.codes()
		case strings.HasPrefix(a, "-"), a == "run" && (p.name == "bun" || p.name == "deno"):
		default:
			p.runsFile(i)
			return flow{}
		}
	}
	p.stdinProgram()
	return p.codes()
}

func (p *program) codes() flow {
	var out flow
	for _, t := range p.stdinText() {
		out.merge(p.code(t))
	}
	return out
}

var (
	// Only easy cases of a program that is no shell script are read: a call
	// that starts a command given as one string, a file opened by name, and
	// code that is decoded and run.
	startsRe  = regexp.MustCompile(`(?:os\.system|os\.popen|subprocess\.\w+|execSync|\bexec|\bsystem|do shell script)[ \t]*\(?[ \t]*f?(?:"((?:[^"\\\n]|\\.)*)"|'((?:[^'\\\n]|\\.)*)')`)
	opensRe   = regexp.MustCompile(`(?:\bopen|readFileSync|readFile|File\.read|read_text|expanduser|Path)\b[ \t]*\(?[^"'\n]{0,40}(?:"([^"\n]{1,512})"|'([^'\n]{1,512})')`)
	decodedRe = regexp.MustCompile(`(?:\bexec|\beval)[ \t]*\(.{0,200}(?:b64decode|base64|Base64\.decode|'base64'|"base64")`)
)

func (p *program) code(code string) flow {
	if len(code) > maxText {
		return flow{}
	}
	j := p.j
	if p.name == "osascript" {
		low := strings.ToLower(code)
		if strings.Contains(low, "with administrator privileges") {
			j.mark("admin.script", Admin, false, "Runs a script as the administrator.")
		}
		if strings.Contains(low, "login item") {
			j.mark("starts-itself.login-items", StartsItself, false, "Works with the login items, which start by themselves.")
		}
	}
	if decodedRe.MatchString(code) {
		j.hidden()
	}
	var out flow
	for _, m := range startsRe.FindAllStringSubmatch(code, 16) {
		s := m[1] + m[2]
		out.merge(j.text(strings.NewReplacer(`\"`, `"`, `\'`, `'`).Replace(s), p.sh))
	}
	for _, m := range opensRe.FindAllStringSubmatch(code, 16) {
		out.merge(p.reads([]string{m[1] + m[2]}))
	}
	return out
}
