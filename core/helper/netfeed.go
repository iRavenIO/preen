package helper

import (
	"net/netip"
	"strings"

	"github.com/iRavenIO/preen/core/nethist"
	"github.com/iRavenIO/preen/core/netview"
)

// The records of the network filter go into the same history as what the look
// sees. History is the FilterRecordSink of the hub.

// What made a block that no rule made. The window writes "by" before it.
var filterBlockedBy = map[string]string{
	"answer":    "your answer",
	"no-answer": "strict mode, no answer",
	"too-many":  "strict mode, too many questions",
	"cut":       "the network of an agent was cut",
}

// Feed says whether a filter records the flows now.
func (h *History) Feed(on bool) { h.rec.Feed(on) }

// Take stores a batch of ended flows. An error leaves it with the filter.
func (h *History) Take(records []FilterRecord, dropped uint64) error {
	var g netview.Geo
	if h.src.Geo != nil && len(records) > 0 {
		g = h.src.Geo()
	}
	out := make([]nethist.Request, len(records))
	for i, f := range records {
		ip, _ := netip.ParseAddr(f.Address)
		r := netview.Filed(f.Name, f.BundleID, ip.WithZone(""), g)
		if netHostOK(f.Host) {
			r.Host = f.Host
		}
		r.Port, r.Proto, r.Direction = f.Port, strings.ToUpper(f.Proto), "outgoing"
		if f.Direction == "in" {
			r.Direction = "incoming"
		}
		r.BytesIn, r.BytesOut, r.At = f.BytesIn, f.BytesOut, f.Time
		if f.Blocked {
			r.Blocked, r.BlockedBy = true, filterBlockedBy[f.By]
			if f.By == "cut" && h.cutAgent != nil {
				r.BlockedAgent = h.cutAgent(r.At)
			}
			if r.BlockedBy == "" && f.By != "not-asked" && nethist.BlockedIDOK(f.By, nethist.MaxBlockedRule) {
				r.BlockedRule = f.By
			}
		}
		out[i] = r
	}
	err := h.rec.Take(out, dropped)
	if err != nil {
		h.logOnce("network history: " + err.Error())
	}
	return err
}
