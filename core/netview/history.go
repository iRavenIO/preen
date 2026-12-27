package netview

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/iRavenIO/preen/core/nethist"
)

// The wire of the network history. The helper sends
// these bodies in its net_live and net_history replies, and the engine sends
// the same bodies to the window, from the helper's checked reply or from its
// own recorder.

// LiveRequest is one request as the window sees it: no app fields, as the
// app it belongs to holds it.
type LiveRequest struct {
	Seq         uint64   `json:"seq"`
	At          int64    `json:"at"`
	Ended       int64    `json:"ended,omitempty"`
	Host        string   `json:"host,omitempty"`
	IP          string   `json:"ip"`
	Port        uint16   `json:"port"`
	Proto       string   `json:"proto"`
	Direction   string   `json:"direction"`
	Country     string   `json:"country,omitempty"`
	CountryName string   `json:"country_name,omitempty"`
	Place       string   `json:"place,omitempty"`
	Lon         *float64 `json:"lon,omitempty"`
	Lat         *float64 `json:"lat,omitempty"`
	BytesIn     uint64   `json:"bytes_in"`
	BytesOut    uint64   `json:"bytes_out"`
	Blocked     bool     `json:"blocked,omitempty"`
	BlockedBy   string   `json:"blocked_by,omitempty"`
	BlockedList string   `json:"blocked_list,omitempty"`
	BlockedRule string   `json:"blocked_rule,omitempty"`
	// BlockedAgent names the agent of a network cut.
	BlockedAgent string `json:"blocked_agent,omitempty"`
}

// BlockedRequest is one blocked request of net_live's list Blocked, with the
// key and the name of its app. Events have the same form.
type BlockedRequest struct {
	LiveRequest
	App  string `json:"app,omitempty"`
	Name string `json:"name,omitempty"`
	// AppPath is the app's bundle, for its icon only.
	AppPath string `json:"app_path,omitempty"`
}

// LiveApp is one app with its totals since recording began and its last
// requests, newest first.
type LiveApp struct {
	Key      string        `json:"key"`
	Name     string        `json:"name"`
	BundleID string        `json:"bundle_id,omitempty"`
	Path     string        `json:"path,omitempty"`
	LastAt   int64         `json:"last_at"`
	Requests uint64        `json:"requests"`
	Blocked  uint64        `json:"blocked,omitempty"`
	BytesIn  uint64        `json:"bytes_in"`
	BytesOut uint64        `json:"bytes_out"`
	Open     int           `json:"open"`
	Recent   []LiveRequest `json:"recent"`
}

// Live is the body of net_live. Missed counts the connections that were not
// recorded; Truncated says that the reply was cut to fit (the helper's
// replies are at most 512 KiB).
type Live struct {
	Epoch      string           `json:"epoch"`
	Seq        uint64           `json:"seq"`
	Since      int64            `json:"since"`
	TotalIn    uint64           `json:"total_in"`
	TotalOut   uint64           `json:"total_out"`
	Recording  bool             `json:"recording"`
	Sizes      bool             `json:"sizes"`
	Unreadable int              `json:"unreadable"`
	Missed     int              `json:"missed,omitempty"`
	Truncated  bool             `json:"truncated,omitempty"`
	Apps       []LiveApp        `json:"apps"`
	Events     []BlockedRequest `json:"events"`
	// Blocked holds the blocked requests since the recorder started, newest
	// first, at most nethist.MaxBlocked.
	Blocked []BlockedRequest `json:"blocked"`
	// Record is the setting "Record network history": "on", "off" or
	// "unknown"; empty from a program that does not say. RecordChosen says a
	// person chose it, and RecordOffSince when it was turned off.
	Record         string `json:"record,omitempty"`
	RecordChosen   bool   `json:"record_chosen,omitempty"`
	RecordOffSince int64  `json:"record_off_since,omitempty"`
}

// HistoryPage is the body of net_history: one page of an app's requests,
// newest first. Next is empty at the end.
type HistoryPage struct {
	Requests      []LiveRequest `json:"requests"`
	Next          string        `json:"next"`
	DroppedBefore int64         `json:"dropped_before,omitempty"`
	Unreadable    int           `json:"unreadable,omitempty"`
}

// LogPage is the body of fw_log: blocked requests with their app, newest
// first. Next is empty at the end.
type LogPage struct {
	Requests []BlockedRequest `json:"requests"`
	Next     string           `json:"next"`
}

// LogOf is the wire form of a page of blocked requests.
func LogOf(reqs []nethist.Request, next string) LogPage {
	out := LogPage{Requests: make([]BlockedRequest, 0, len(reqs)), Next: next}
	for _, r := range reqs {
		out.Requests = append(out.Requests, BlockedRequest{LiveRequest: RequestOf(r), App: r.AppKey, Name: r.App})
	}
	return out
}

// NewEpoch is a new random epoch: 16 lower-case hex characters.
func NewEpoch() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("netview: no random bytes: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// RequestOf is the wire form of a stored request.
func RequestOf(r nethist.Request) LiveRequest {
	return LiveRequest{Seq: r.Seq, At: r.At, Ended: r.Ended, Host: r.Host, IP: r.IP, Port: r.Port, Proto: r.Proto,
		Direction: r.Direction, Country: r.Country, CountryName: r.CountryName, Place: r.Place, Lon: r.Lon, Lat: r.Lat,
		BytesIn: r.BytesIn, BytesOut: r.BytesOut, Blocked: r.Blocked, BlockedBy: r.BlockedBy,
		BlockedList: r.BlockedList, BlockedRule: r.BlockedRule, BlockedAgent: r.BlockedAgent}
}

func requestsOf(rs []nethist.Request) []LiveRequest {
	out := make([]LiveRequest, 0, len(rs))
	for _, r := range rs {
		out = append(out, RequestOf(r))
	}
	return out
}

// namedOf is the wire form of requests with the key and the name of each app.
func namedOf(rs []nethist.Request) []BlockedRequest {
	out := make([]BlockedRequest, 0, len(rs))
	for _, r := range rs {
		path := ""
		if ValidAppPath(r.Path) {
			path = r.Path
		}
		out = append(out, BlockedRequest{LiveRequest: RequestOf(r), App: r.AppKey, Name: r.App, AppPath: path})
	}
	return out
}

// LiveOf is the wire form of the recorder's state.
func LiveOf(l nethist.Live) Live {
	out := Live{Epoch: l.Epoch, Seq: l.Seq, Since: l.Since, TotalIn: l.BytesIn, TotalOut: l.BytesOut, Recording: true,
		Record: l.Record, RecordChosen: l.RecordChosen, RecordOffSince: l.RecordOffSince,
		Sizes: l.Sizes, Unreadable: l.Unreadable, Missed: l.Missed, Apps: make([]LiveApp, 0, len(l.Apps)),
		Events: namedOf(l.Events), Blocked: namedOf(l.Blocked)}
	for _, a := range l.Apps {
		out.Apps = append(out.Apps, LiveApp{Key: a.Key, Name: a.Name, BundleID: a.BundleID, Path: a.Path, LastAt: a.Last,
			Requests: a.Requests, Blocked: a.Blocked, BytesIn: a.BytesIn, BytesOut: a.BytesOut, Open: a.Open, Recent: requestsOf(a.Recent)})
	}
	return out
}

// NotRecording is the net_live of a program that does not record: no
// history, and recording false, under the given epoch.
func NotRecording(epoch string) Live {
	return Live{Epoch: epoch, Apps: []LiveApp{}, Events: []BlockedRequest{}, Blocked: []BlockedRequest{}}
}

// PageOf is the wire form of a page of the store.
func PageOf(p nethist.Page) HistoryPage {
	return HistoryPage{Requests: requestsOf(p.Requests), Next: string(p.Next), DroppedBefore: p.DroppedBefore,
		Unreadable: p.Unreadable}
}
