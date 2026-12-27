package look

// What goes to and comes from another computer.

import (
	"net/netip"
	"path"
	"slices"
	"strings"
)

// local says whether a host is this Mac or one of its own network.
func local(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".test") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && (a.IsLoopback() || a.IsPrivate() || a.IsUnspecified() || a.IsLinkLocalUnicast())
}

// address takes an address apart into its scheme, host and path.
func address(u string) (scheme, host, rest string) {
	if s, r, ok := strings.Cut(u, "://"); ok {
		scheme, u = strings.ToLower(s), r
	}
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u, rest = u[:i], u[i:]
	}
	if i := strings.LastIndexByte(u, '@'); i >= 0 {
		u = u[i+1:]
	}
	if strings.HasPrefix(u, "[") {
		host, _, _ = strings.Cut(u[1:], "]")
	} else if strings.Count(u, ":") == 1 {
		host, _, _ = strings.Cut(u, ":")
	} else {
		host = u
	}
	return scheme, host, rest
}

// installers are the well-known install scripts, by host and start of path.
// The list of the data file replaces this one.
var installers = []Installer{
	{"raw.githubusercontent.com", "/Homebrew/install/"},
	{"sh.rustup.rs", ""},
	{"astral.sh", "/uv/"},
	{"raw.githubusercontent.com", "/nvm-sh/nvm/"},
	{"bun.sh", "/install"},
	{"bun.com", "/install"},
	{"deno.land", "/install.sh"},
	{"deno.land", "/x/install/"},
	{"get.pnpm.io", "/install.sh"},
	{"get.docker.com", ""},
}

func (j *judge) wellKnown(u string) bool {
	scheme, host, rest := address(u)
	if scheme == "http" || strings.Contains(rest, "..") || strings.ContainsAny(u, "@$") {
		return false
	}
	return slices.ContainsFunc(j.w.installers, func(i Installer) bool {
		return strings.EqualFold(host, i.Host) && (i.Path == "" || strings.HasPrefix(rest, i.Path))
	})
}

// downloadRun marks what comes from another computer and is run at once.
func (j *judge) downloadRun(urls []string) {
	if slices.ContainsFunc(urls, func(u string) bool { return !j.wellKnown(u) }) {
		j.mark("run-download.unknown", RunDownload, true, "Downloads a program and runs it at once.")
		return
	}
	j.mark("run-download.installer", RunDownload, false, "Downloads a well-known installer and runs it at once.")
}

func (j *judge) secretSent(s *secret) {
	j.mark("secret-sent.upload", SecretSent, true, "Sends "+s.what+" to another computer.")
}

func (j *judge) fileSent() {
	j.mark("file-sent.upload", FileSent, false, "Uploads a file to another computer.")
}

// sends judges what goes to another computer: the files by name, and data that
// came by a pipe, a redirection or a substitution.
func (p *program) sends(files []string, stdin bool) {
	for _, f := range files {
		if f == "-" || f == "" {
			stdin = true
			continue
		}
		if s, ok := p.j.secretAt(p.file(f)); ok {
			p.j.secretSent(&s)
		} else {
			p.j.fileSent()
		}
	}
	if stdin && p.in.secret != nil {
		p.j.secretSent(p.in.secret)
	}
}

// The flags of curl and wget that take the next word.
const curlValued = "XHdFTouAebcmwDKxErCY"

var longValued = map[string]bool{"--data": true, "--data-binary": true, "--data-raw": true, "--data-urlencode": true, "--data-ascii": true,
	"--json": true, "--form": true, "--form-string": true, "--upload-file": true, "--header": true, "--request": true, "--output": true,
	"--user": true, "--user-agent": true, "--referer": true, "--cookie": true, "--cookie-jar": true, "--max-time": true,
	"--connect-timeout": true, "--retry": true, "--write-out": true, "--dump-header": true, "--config": true, "--proxy": true,
	"--cert": true, "--key": true, "--cacert": true, "--url": true, "--post-data": true, "--post-file": true, "--body-data": true,
	"--body-file": true, "--method": true, "--output-document": true, "--output-file": true, "--timeout": true, "--tries": true,
	"--directory-prefix": true, "--proto": true, "--proto-redir": true}

func (p *program) web() flow {
	wget := p.name == "wget"
	var urls, files []string
	var save string
	data, stdin, remoteName, spider := false, false, false, false
	value := func(flag, v string) {
		switch flag {
		case "url":
			urls = append(urls, v)
		case "o", "output":
			if !wget {
				save = v
			}
		case "O", "output-document":
			save = v
		case "T", "upload-file":
			if !wget {
				data = true
				files = append(files, v)
			}
		case "F", "form":
			data = true
			if _, f, ok := strings.Cut(v, "="); ok && f != "" && (f[0] == '@' || f[0] == '<') {
				f, _, _ = strings.Cut(f[1:], ";")
				files = append(files, f)
			}
		case "d", "data", "data-binary", "data-ascii", "json", "data-urlencode":
			data = true
			if f, ok := strings.CutPrefix(v, "@"); ok {
				files = append(files, f)
			}
		case "data-raw", "form-string", "post-data", "body-data":
			data = true
		case "post-file", "body-file":
			data = true
			files = append(files, v)
		}
	}
	for i := 0; i < len(p.args); i++ {
		a := p.args[i]
		next := func() string {
			if i+1 < len(p.args) {
				i++
				return p.args[i]
			}
			return ""
		}
		switch {
		case strings.HasPrefix(a, "--"):
			name, v, eq := strings.Cut(a, "=")
			if !eq && longValued[name] {
				v = next()
			}
			spider = spider || name == "--spider" || name == "--head"
			remoteName = remoteName || name == "--remote-name"
			value(name[2:], v)
		case len(a) > 1 && a[0] == '-':
			for k := 1; k < len(a); k++ {
				c := a[k : k+1]
				valued := strings.Contains(curlValued, c)
				if wget {
					valued = strings.Contains("OoPUteaiw", c)
				}
				remoteName = remoteName || !wget && c == "O"
				spider = spider || !wget && c == "I"
				if !valued {
					continue
				}
				v := a[k+1:]
				if v == "" {
					v = next()
				}
				value(c, v)
				break
			}
		case a != "-":
			urls = append(urls, a)
		}
	}
	remote := len(urls) == 0
	var far []string
	for _, u := range urls {
		if _, host, _ := address(u); !local(host) {
			remote = true
			far = append(far, u)
		}
	}
	if remote {
		// What a substitution puts into any word goes along.
		if p.given.secret != nil {
			p.j.secretSent(p.given.secret)
		}
		if p.fed.secret != nil && data {
			p.j.secretSent(p.fed.secret)
		}
		stdin = data && (slices.Contains(files, "-") || slices.Contains(files, "") || p.in.secret != nil && data)
		p.sends(files, stdin)
	}
	var out flow
	if spider || len(far) == 0 {
		return out
	}
	// wget writes a file unless it is told to write to its output.
	if (wget && save == "" || remoteName) && len(urls) > 0 {
		_, _, rest := address(urls[len(urls)-1])
		rest, _, _ = strings.Cut(rest, "?")
		if save = path.Base(rest); save == "/" || save == "." {
			save = "index.html"
		}
	}
	if save != "" && save != "-" {
		p.sh.loaded[p.file(save)] = far
		return out
	}
	out.download = far
	return out
}

// remoteHost gives the host of a target such as user@host:path.
func remoteHost(s string) (string, bool) {
	if scheme, host, _ := address(s); scheme != "" {
		return host, scheme != "file"
	}
	head, _, ok := strings.Cut(s, ":")
	if !ok || strings.Contains(head, "/") || len(head) < 2 {
		return "", false
	}
	_, host, _ := address(head)
	return host, true
}

// copyOut is scp and rsync. The key named with -i only signs in.
func (p *program) copyOut() {
	files := p.plain("-i", "-o", "-P", "-F", "-c", "-l", "-S", "-J", "-e", "--exclude", "--include", "--rsh")
	if len(files) < 2 {
		return
	}
	host, ok := remoteHost(files[len(files)-1])
	if !ok || local(host) {
		return
	}
	var out []string
	for _, f := range files[:len(files)-1] {
		if _, far := remoteHost(f); !far {
			out = append(out, f)
		}
	}
	p.sends(out, false)
}

func (p *program) netcat() {
	to := p.plain("-w", "-i", "-p", "-s", "-x", "-X")
	if p.short('l') || len(to) == 0 || local(to[0]) {
		return
	}
	for _, r := range p.c.redirs {
		if r.op == "<" {
			p.sends([]string{r.to.s}, false)
		}
	}
	p.sends(nil, true)
	if p.given.secret != nil {
		p.j.secretSent(p.given.secret)
	}
}

// ssh sends what it reads. What it runs there runs on the other computer and is
// not judged.
func (p *program) ssh() {
	to := p.plain("-i", "-o", "-p", "-F", "-l", "-L", "-R", "-D", "-J", "-c", "-m", "-W", "-b", "-E")
	if len(to) == 0 {
		return
	}
	_, host, _ := address(to[0])
	if local(host) {
		return
	}
	p.sends(nil, true)
	if p.given.secret != nil {
		p.j.secretSent(p.given.secret)
	}
}

// cloud is aws s3 cp and gh gist create.
func (p *program) cloud() {
	a := p.plain("--profile", "--region", "-d", "--desc", "-f", "--filename")
	switch {
	case p.name == "aws" && len(a) == 4 && a[0] == "s3" && (a[1] == "cp" || a[1] == "mv" || a[1] == "sync"):
		if strings.HasPrefix(a[3], "s3://") && !strings.HasPrefix(a[2], "s3://") {
			p.sends([]string{a[2]}, false)
		}
	case p.name == "gh" && len(a) >= 2 && a[0] == "gist" && a[1] == "create":
		p.sends(a[2:], len(a) == 2)
	}
}
