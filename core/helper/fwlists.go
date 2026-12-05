package helper

import (
	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
)

// FirewallListKinds maps each built-in list id to the data kind it reads.
var FirewallListKinds = map[string]string{
	"trackers": datafile.BlocklistTrackersKind,
	"malware":  datafile.BlocklistMalwareKind,
}

// FirewallLists gives the Lists func of the firewall service: each built-in
// list loaded from the places of its kind, signature first, for this Preen
// version. A kind that does not load (no file, a bad signature, any datafile
// error) is absent: it blocks nothing and raises no error.
func FirewallLists(places func(kind string) datafile.Places, version string) func() map[string]firewall.ListData {
	return func() map[string]firewall.ListData {
		out := make(map[string]firewall.ListData, len(FirewallListKinds))
		for id, kind := range FirewallListKinds {
			b, v, err := datafile.LoadBlocklist(places(kind), kind, version)
			if err != nil {
				continue
			}
			out[id] = firewall.ListData{Name: b.Name, Source: b.Source, Licence: b.Licence, Domains: b.Domains, Version: v}
		}
		return out
	}
}
