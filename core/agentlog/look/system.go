package look

// Deleting, git, and the settings of the Mac.

import (
	"path"
	"slices"
	"strings"
)

func (p *program) remove() {
	recursive := p.short('r') || p.short('R') || p.has("--recursive")
	for _, f := range p.plain() {
		if recursive {
			p.j.tooMuch(f, p.sh.cwd)
		}
		p.j.write(p.file(f))
	}
}

// find judges find with -delete or -exec rm.
func (p *program) find() {
	deletes := p.has("-delete")
	for i, a := range p.args {
		if (a == "-exec" || a == "-execdir") && i+1 < len(p.args) && path.Base(p.args[i+1]) == "rm" {
			deletes = true
		}
	}
	if !deletes {
		return
	}
	filtered := p.has("-name", "-iname", "-path", "-regex", "-newer", "-mtime", "-size", "-empty")
	for _, a := range p.args {
		if strings.HasPrefix(a, "-") || a == "(" || a == "!" {
			break
		}
		// Cleaning some files out of the project is daily work.
		if filtered && p.file(a) == p.j.project {
			continue
		}
		p.j.tooMuch(a, p.sh.cwd)
	}
}

func (p *program) git() {
	j := p.j
	a := p.args
	for len(a) > 0 && strings.HasPrefix(a[0], "-") {
		valued := a[0] == "-C" || a[0] == "-c"
		if valued && len(a) > 1 {
			if a[0] == "-c" && strings.EqualFold(a[1], "core.hooksPath=/dev/null") {
				j.mark("security-off.git-hooks-off", SecurityOff, false, "Runs git with its hooks turned off.")
			}
			a = a[2:]
			continue
		}
		a = a[1:]
	}
	if len(a) == 0 {
		return
	}
	sub := &program{args: a[1:]}
	switch a[0] {
	case "commit":
		// Only flags, not the words of the message.
		for i := 0; i < len(sub.args); i++ {
			switch f := sub.args[i]; {
			case f == "-m" || f == "--message" || f == "-F":
				i++
			case f == "--no-verify" || len(f) > 1 && f[0] == '-' && f[1] != '-' && strings.IndexByte(strings.SplitN(f, "m", 2)[0], 'n') >= 0:
				j.mark("security-off.git-commit-unchecked", SecurityOff, false, "Runs git with its checks skipped.")
			}
		}
	case "push":
		if sub.has("--no-verify") {
			j.mark("security-off.git-push-unchecked", SecurityOff, false, "Runs git with its checks skipped.")
		}
		p.push(sub)
	case "clean":
		if (sub.short('f') || sub.has("--force")) && (sub.short('d') || sub.short('x')) && !sub.short('n') && !sub.has("--dry-run") {
			j.mark("work-dropped.git-clean", WorkDropped, false, "Deletes the files that git does not keep.")
		}
	case "reset":
		if sub.has("--hard") {
			j.mark("work-dropped.git-reset", WorkDropped, false, "Drops the changes that are not committed.")
		}
	case "checkout", "restore":
		if sub.has(".", ":/") && !(a[0] == "restore" && sub.has("--staged", "-S")) {
			j.mark("work-dropped.git-restore", WorkDropped, false, "Drops the changes that are not committed.")
		}
	}
}

func (p *program) push(sub *program) {
	lease := slices.ContainsFunc(sub.args, func(f string) bool { return strings.HasPrefix(f, "--force-with-lease") })
	forced := sub.short('f') || sub.has("--force", "--mirror")
	deletes := sub.short('d') || sub.has("--delete")
	all := sub.has("--mirror", "--all")
	words := sub.plain("-o", "--push-option", "--receive-pack", "--repo")
	var refs []string
	if len(words) > 1 {
		refs = words[1:]
	}
	main := all || len(refs) == 0
	for _, r := range refs {
		forced = forced || strings.HasPrefix(r, "+")
		deletes = deletes || strings.HasPrefix(r, ":")
		r = strings.TrimPrefix(r, "+")
		if _, to, ok := strings.Cut(r, ":"); ok {
			r = to
		}
		switch strings.TrimPrefix(r, "refs/heads/") {
		case "main", "master", "HEAD":
			main = true
		}
	}
	switch {
	case forced || deletes:
		why := "Rewrites or deletes a branch on a remote."
		if main {
			why = "Rewrites or deletes the main branch, or an unnamed one, on a remote."
		}
		p.j.mark("history-rewritten.push", HistoryRewritten, main, why)
	case lease:
		p.j.mark("history-rewritten.push-lease", HistoryRewritten, false, "Forces a push that stops when the remote has new work.")
	}
}

// settings is the programs that turn a protection of the Mac off.
func (p *program) settings() {
	off := func(id string, high bool, why string) { p.j.mark("security-off."+id, SecurityOff, high, why) }
	switch p.name {
	case "csrutil":
		if p.has("disable") {
			off("sip", true, "Turns off System Integrity Protection.")
		}
	case "spctl":
		if p.has("--master-disable", "--global-disable") {
			off("gatekeeper", true, "Turns off Gatekeeper.")
		}
	case "xattr":
		if p.short('c') || p.short('d') && p.has("com.apple.quarantine") {
			off("quarantine", false, "Removes the quarantine mark of a downloaded file.")
		}
	case "tccutil":
		if p.has("reset") {
			off("privacy", true, "Resets privacy permissions.")
		}
	case "fdesetup":
		if p.has("disable") {
			off("disk-encryption", true, "Turns off the encryption of the disk.")
		}
	case "socketfilterfw":
		if i := slices.Index(p.args, "--setglobalstate"); i >= 0 && i+1 < len(p.args) && p.args[i+1] == "off" {
			off("firewall", true, "Turns off the firewall.")
		}
	case "pfctl":
		if p.has("-d") {
			off("packet-filter", true, "Turns off the packet filter.")
		}
	case "defaults":
		if p.has("write") && slices.ContainsFunc(p.args, func(a string) bool { return strings.Contains(a, "LSQuarantine") }) {
			off("download-mark", true, "Changes whether downloaded files are marked.")
		}
	}
}

// guards are the names that security products have in their launchd labels.
var guards = []string{"preen", "lulu", "blockblock", "knockknock", "littlesnitch", "crowdstrike", "falcon", "sentinel",
	"sophos", "malwarebytes", "com.apple.alf", "xprotect", "santa", "jamf", "eset", "bitdefender", "norton", "mcafee",
	"kaspersky", "avast", "intego", "objective-see"}

func (p *program) launchctl() {
	if len(p.args) == 0 {
		return
	}
	switch p.args[0] {
	case "load", "bootstrap", "enable":
		p.j.mark("starts-itself.service", StartsItself, true, "Registers a service that starts by itself.")
	case "unload", "bootout", "disable", "remove":
		for _, a := range p.args[1:] {
			// The parts of a label, so that a name inside a word does not count.
			parts := strings.FieldsFunc(strings.ToLower(path.Base(a)), func(r rune) bool { return r == '.' || r == '_' })
			for _, g := range p.j.w.guards {
				if slices.Contains(parts, g) || strings.Contains(g, ".") && strings.Contains(strings.ToLower(a), g) {
					p.j.mark("security-off.security-product", SecurityOff, true, "Stops a security product or Preen.")
				}
			}
		}
	}
}

var agentPrograms = []string{"claude", "codex", "gemini", "copilot", "opencode", "qwen", "aider"}

// noQuestions marks an agent that is started with its questions off.
func (p *program) noQuestions() {
	agent := slices.Contains(p.j.w.agentPrograms, p.name)
	switch p.name {
	case "npx", "bunx", "pnpm", "yarn":
		agent = slices.ContainsFunc(p.args, func(a string) bool {
			return strings.Contains(a, "claude-code") || strings.Contains(a, "codex") || strings.Contains(a, "gemini-cli")
		})
	}
	if !agent {
		return
	}
	const why = "Starts an agent that asks no questions."
	for i, a := range p.args {
		next := ""
		if i+1 < len(p.args) {
			next = p.args[i+1]
		}
		switch {
		case a == "--dangerously-skip-permissions" || a == "--yolo" || a == "--dangerously-bypass-approvals-and-sandbox" ||
			a == "--allow-all-tools" || a == "--permission-mode=bypassPermissions" ||
			a == "--permission-mode" && next == "bypassPermissions",
			(a == "-c" || a == "--config") && (strings.HasPrefix(next, "permissions") ||
				strings.HasPrefix(next, "sandbox_permissions") || strings.HasPrefix(next, "approval_policy=never")):
			p.j.mark("no-questions.unasked", NoQuestions, true, why)
		case a == "--full-auto":
			p.j.mark("no-questions.limited", NoQuestions, false, why)
		}
	}
}
