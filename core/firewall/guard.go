package firewall

import (
	"slices"
	"strings"
)

// guardNames are the host names of Apple's software update and security data.
// A block made from a name never takes the addresses learned for them, so a
// list or a wide rule can never cut the Mac off from fixing itself. This is the
// one list; the addresses the helper itself needs (the Mac's name servers and
// gateways) are in Inputs.Keep. The person's own rule for exactly one of
// these names is honoured, a list never is.
var guardNames = []string{
	"configuration.apple.com",
	"gdmf.apple.com",
	"gg.apple.com",
	"gs.apple.com",
	"mesu.apple.com",
	"ocsp.apple.com",
	"ocsp2.apple.com",
	"oscdn.apple.com",
	"swcdn.apple.com",
	"swdist.apple.com",
	"swdownload.apple.com",
	"swscan.apple.com",
	"updates-http.cdn-apple.com",
	"updates.cdn-apple.com",
	"valid.apple.com",
	"xp.apple.com",
}

// GuardNames gives the guard names, sorted.
func GuardNames() []string { return slices.Clone(guardNames) }

// guardHits gives the guard names a block of name would reach: name itself,
// and with subdomains every guard name under it (apple.com, cdn-apple.com).
// name is in canonical form.
func guardHits(name string, subdomains bool) []string {
	var out []string
	for _, g := range guardNames {
		if g == name || (subdomains && strings.HasSuffix(g, "."+name)) {
			out = append(out, g)
		}
	}
	return out
}

// isGuardName says whether name is exactly one guard name.
func isGuardName(name string) bool { return slices.Contains(guardNames, name) }

// withGuards gives in with the learned addresses of every guard name added to
// Keep: the rules pass them before any block. The caller's slice is not
// changed.
func withGuards(in Inputs) Inputs {
	if in.Resolved == nil {
		return in
	}
	keep := slices.Clone(in.Keep)
	for _, g := range guardNames {
		for _, a := range in.Resolved(g, false) {
			if a.IsValid() {
				keep = append(keep, a.Unmap().WithZone(""))
			}
		}
	}
	in.Keep = keep
	return in
}
