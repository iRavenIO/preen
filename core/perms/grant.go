package perms

import "time"

// The model of one grant (part 8 design 4.1). Every source gives rows of this
// one shape. The privacy databases and the lists map into it; nothing is
// carried that the design does not list: no signature requirement, no code
// identity, no process id, no boot id, no policy id.

// Which database or list gave a grant (Grant.DB).
const (
	DBPerson        = "person"
	DBSystem        = "system"
	DBLocation      = "location"
	DBNotifications = "notifications"
	DBExtensions    = "extensions"
	DBVPN           = "vpn"
	DBStartup       = "startup"
)

// Who read a grant (Grant.ReadBy). This step reads as the person only.
const (
	ReadByPerson        = "person"
	ReadByAdministrator = "administrator"
)

// States of the program of a path client (Grant.Tool).
const (
	ToolPresent = "present"
	ToolMissing = "missing"
	ToolUnknown = "unknown"
)

// Buckets a grant can be listed in besides its app (Row.Bucket).
const (
	BucketNone     = ""
	BucketLeftover = "leftover"
	BucketTool     = "command-line-tool"
)

// Grant is one grant in the shape of design 4.1.
type Grant struct {
	// Service is the raw name; ServiceKey is Apple's short name when it is on
	// Apple's documented tccutil list, else empty.
	Service    string
	ServiceKey string
	// Name is the plain name shown in the window.
	Name string
	// Client is a bundle id or an absolute path, by ClientKind.
	Client     string
	ClientKind string
	// Tool is, for a path client, present, missing or unknown; else empty.
	Tool    string
	State   string
	Changed time.Time
	DB      string
	ReadBy  string
	// Target is, for Automation, the bundle id of the controlled app.
	Target string
	Tie
	// Remove says how the grant is removed: tccutil, with-app, settings (with
	// Pane), needs-admin or none (with RemoveWhy).
	Remove    string
	RemoveWhy string
	Pane      string
}

func dbOfSource(source string) string {
	switch source {
	case SourcePersonTCC:
		return DBPerson
	case SourceSystemTCC:
		return DBSystem
	case SourceLocation:
		return DBLocation
	case SourceNotifications:
		return DBNotifications
	case SourceSystemExtensions:
		return DBExtensions
	case SourceVPN:
		return DBVPN
	case SourceStartup:
		return DBStartup
	}
	return ""
}

// toolOf says, for a path client, whether its program is there. A client of
// another kind has none; a path that is not clean text or not a clean absolute
// path is unknown.
func toolOf(kind, client string, state func(string) string) string {
	if kind != KindPath {
		return ""
	}
	if !cleanText(client) || state == nil {
		return ToolUnknown
	}
	switch state(client) {
	case ToolPresent:
		return ToolPresent
	case ToolMissing:
		return ToolMissing
	}
	return ToolUnknown
}

// GrantOfTCC maps one decision of a privacy database into a grant. The tie and
// the removal are filled by the snapshot, which knows the apps.
func GrantOfTCC(source string, r TCCRow, toolState func(string) string) Grant {
	plain, _ := PlainKey(r.Service)
	g := Grant{Service: r.Service, Name: plain, Client: r.Client, ClientKind: r.Kind,
		Tool: toolOf(r.Kind, r.Client, toolState), State: r.State, Changed: r.Changed,
		DB: dbOfSource(source), ReadBy: ReadByPerson, Target: r.Target}
	if s, ok := ServiceByKey(r.Service); ok && s.Documented {
		g.ServiceKey = s.Short
	}
	return g
}

// GrantOfListed maps one app of a list (Location Services, notifications,
// system extensions, VPN) into a grant. The service is a fixed word.
func GrantOfListed(source string, a ListedApp) Grant {
	service, plain := "", ""
	switch source {
	case SourceLocation:
		service, plain = "location", "Location Services"
	case SourceNotifications:
		service, plain = "notifications", "Notifications"
	case SourceSystemExtensions:
		service, plain = "system-extension", "System extension"
	case SourceVPN:
		service, plain = "vpn", "VPN or network extension"
	}
	return Grant{Service: service, Name: plain, Client: a.BundleID, ClientKind: KindBundle, State: a.State,
		DB: dbOfSource(source), ReadBy: ReadByPerson}
}

// Grant gives the row in the shape of design 4.1.
func (r Row) Grant() Grant {
	g := Grant{Service: r.Service, Name: r.Plain, Client: r.Client, ClientKind: r.ClientKind, Tool: r.Tool,
		State: r.State, Changed: r.Changed, DB: r.DB, ReadBy: r.ReadBy, Target: r.Target, Tie: r.Tie,
		Remove: r.Remove, RemoveWhy: r.RemoveWhy, Pane: r.Pane}
	if s, ok := ServiceByKey(r.Service); ok && s.Documented {
		g.ServiceKey = s.Short
	}
	return g
}

// classify says which bucket a row belongs to besides its app (design 4.6). It
// is called after the last tie, so a gone tie of an incomplete index is already
// untied. Apple's ids never count. A denied row counts like any other.
func classify(r *Row) string {
	if !FeedsLeftovers(r.Source) {
		return BucketNone
	}
	if r.Role == RoleControlledBy {
		return BucketNone
	}
	switch r.ClientKind {
	case KindBundle:
		if r.Section == SectionGone && !isAppleID(r.Client) && !isPreenID(r.Client) && !r.Odd {
			return BucketLeftover
		}
	case KindPath:
		switch {
		case r.Odd, isAppleID(r.Client), isPreenID(r.Client):
		case r.Tool == ToolMissing:
			return BucketLeftover
		case r.Tool == ToolPresent && r.Section == SectionUntie && r.Why == WhyNoBundle:
			return BucketTool
		}
	}
	return BucketNone
}

// FeedsLeftovers says whether a source feeds the group of leftover permissions;
// a source of another kind that cannot be read does not make the group short.
func FeedsLeftovers(source string) bool {
	switch source {
	case SourcePersonTCC, SourceSystemTCC, SourceLocation, SourceNotifications, SourceSystemExtensions, SourceVPN:
		return true
	}
	return false
}
