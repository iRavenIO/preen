// Package fwlists loads the built-in firewall lists. It is pure Go, so the
// command line can use it without linking the helper's listener.
package fwlists

import (
	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
)

// Kinds maps each built-in list id of the catalogue to the data kind it reads.
var Kinds = kinds()

func kinds() map[string]string {
	out := map[string]string{}
	for _, id := range firewall.DataListIDs() {
		out[id] = datafile.BlocklistKind(id)
	}
	return out
}

// Lists gives the Lists func of the firewall service: each built-in
// list loaded from the places of its kind, signature first, for this Preen
// version. A kind that does not load (no file, a bad signature, any datafile
// error) is absent: it blocks nothing and raises no error.
func Lists(places func(kind string) datafile.Places, version string) func() map[string]firewall.ListData {
	return func() map[string]firewall.ListData {
		out := make(map[string]firewall.ListData, len(Kinds))
		for id, kind := range Kinds {
			b, v, err := datafile.LoadBlocklist(places(kind), kind, version)
			if err != nil {
				continue
			}
			out[id] = firewall.ListData{Name: b.Name, Source: b.Source, Licence: b.Licence, Domains: b.Domains, Version: v}
		}
		return out
	}
}
