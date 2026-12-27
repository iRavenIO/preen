package helper

import (
	"crypto/rand"
	"encoding/binary"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/iRavenIO/preen/core/netview"
)

// The questions of strict mode. The
// filter asks, the window of the person at the screen reads and answers. A
// question names an app, a host and an address: none of them goes to the log.

const (
	// maxAsks is how many questions are open at most, as many as flows can wait
	// in the filter.
	maxAsks = 256
	// askLife is how long the filter waits for an answer.
	askLife = 60 * time.Second
	// askPresence is how long after its last fw_asks a window counts as there.
	askPresence = 3 * time.Second
	// askRepeat is how often the filter hears again that somebody is there: it
	// ends that word by itself after 15 seconds without it.
	askRepeat = 5 * time.Second
	// askTick is how often the hub looks whether somebody is still there, so
	// that a change of the person at the screen is noticed soon.
	askTick = time.Second
)

// fwAsk is one question as the window is told it.
type fwAsk struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	BundleID    string `json:"bundle_id,omitempty"`
	Team        string `json:"team,omitempty"`
	Host        string `json:"host,omitempty"`
	Address     string `json:"address"`
	Port        uint16 `json:"port"`
	Direction   string `json:"direction"`
	Country     string `json:"country,omitempty"`
	CountryName string `json:"country_name,omitempty"`
	CanAlways   bool   `json:"can_always"`
	SecondsLeft int    `json:"seconds_left"`
}

// openAsk is one open question. theirs is the number the filter gave it, which
// means something only on the connection that asked.
type openAsk struct {
	fwAsk
	from   *FilterConn
	theirs uint64
	made   time.Time
}

type fwAsksMsg struct {
	head
	Strict bool    `json:"strict"`
	Asks   []fwAsk `json:"asks"`
}

// consoleUser is the owner of /dev/console, which the system gives to the
// person whose session is at the screen. A link is not followed. Root owns it
// at the login window.
func consoleUser() (uint32, bool) {
	fi, err := os.Lstat("/dev/console")
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return 0, false
	}
	return st.Uid, true
}

// randomBase is where the numbers of a helper start: those of the question ids
// and of the table's generation, so that what speaks of an earlier helper's hits
// nothing. It stays below 2^53, which any reader of JSON holds exactly.
func randomBase() uint64 {
	var b [4]byte
	// Read does not fail on macOS.
	_, _ = rand.Read(b[:])
	return uint64(binary.BigEndian.Uint32(b[:])) << 16
}

// countrySink is a sink that knows the country of an address.
type countrySink interface {
	Country(address string) (code, name string)
}

func (h *FilterHub) country(address string) (string, string) {
	h.mu.Lock()
	sink := h.cfg.Sink
	h.mu.Unlock()
	if s, ok := sink.(countrySink); ok {
		return s.Country(address)
	}
	return "", ""
}

// Country is the country of an address as the history files it.
func (h *History) Country(address string) (string, string) {
	ip, err := netip.ParseAddr(address)
	if err != nil || h.src.Geo == nil {
		return "", ""
	}
	r := netview.Filed("", "", ip.WithZone(""), h.src.Geo())
	return r.Country, r.CountryName
}

// ready says whether strict mode may be turned on.
func (h *FilterHub) ready() bool {
	if h == nil {
		return false
	}
	s := h.Status()
	return s.State == FilterOn && s.Current
}

// atScreen says whether uid is the person at the screen. Root is nobody.
func (h *FilterHub) atScreen(uid uint32) bool {
	cu, ok := h.cfg.Console()
	return ok && uid != 0 && cu == uid
}

// expireLocked drops what has ended: the person who left, and the questions
// that nobody is there for, that strict mode no longer asks, or that are old.
func (h *FilterHub) expireLocked() {
	now := h.cfg.Now()
	if h.person != 0 && (!h.atScreen(h.person) || now.Sub(h.seen) >= askPresence) {
		h.person = 0
	}
	if !h.strict || h.person == 0 {
		h.asks = nil
		return
	}
	h.asks = slices.DeleteFunc(h.asks, func(a *openAsk) bool { return now.Sub(a.made) >= askLife })
}

// askingLocked says whether the filter may ask.
func (h *FilterHub) askingLocked() bool { return h.strict && h.person != 0 }

// tellLocked tells the filter of each change of whether it may ask, and says a
// "yes" again while it holds.
func (h *FilterHub) tellLocked() {
	c := h.current
	if c == nil || !c.hello || c.closed || c.replaced {
		return
	}
	now := h.cfg.Now()
	if ask := h.askingLocked(); ask != c.told || ask && now.Sub(c.toldAt) >= askRepeat {
		c.told, c.toldAt = ask, now
		c.presentLocked(ask)
	}
}

func (h *FilterHub) syncLocked() {
	h.expireLocked()
	h.tellLocked()
}

// presentLocked puts a filter_present in line. A "no" still waiting is never
// taken back by a later "yes": the filter has to let go what waits for the
// questions that were dropped. So at most a "no" and a "yes" wait.
func (c *FilterConn) presentLocked(present bool) {
	c.queue = slices.DeleteFunc(c.queue, func(o filterOut) bool {
		return o.kind == outPresent && (o.present || !present)
	})
	c.queue = append(c.queue, filterOut{kind: outPresent, present: present,
		msgs: [][]byte{marshal(filterPresentMsg{Type: filterPresentType, Present: present})}})
	c.kick()
}

// armLocked looks again later while somebody is there.
func (h *FilterHub) armLocked() {
	if h.ticking || h.person == 0 {
		return
	}
	h.ticking = true
	h.cfg.After(min(askTick, askPresence-h.cfg.Now().Sub(h.seen)), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.ticking = false
		h.syncLocked()
		h.armLocked()
	})
}

// askLocked takes a question of the filter.
func (c *FilterConn) askLocked(theirs uint64, ask fwAsk) {
	h := c.h
	h.syncLocked()
	switch {
	case !h.strict:
		c.refuseAskLocked(theirs, CodeUnsupported, "strict mode is off")
	case h.person == 0:
		c.refuseAskLocked(theirs, CodeBusy, "nobody is there to ask")
	case slices.ContainsFunc(h.asks, func(a *openAsk) bool { return a.theirs == theirs }):
		c.refuseAskLocked(theirs, CodeFailed, "the question is open already")
	case len(h.asks) >= maxAsks:
		c.refuseAskLocked(theirs, CodeBusy, "too many questions are open")
	default:
		h.lastAsk++
		ask.ID = h.lastAsk
		h.asks = append(h.asks, &openAsk{fwAsk: ask, from: c, theirs: theirs, made: h.cfg.Now()})
	}
}

func (c *FilterConn) refuseAskLocked(theirs uint64, code, msg string) {
	c.replyLocked(marshal(filterAskErrorMsg{Question: theirs,
		errorMsg: errorMsg{head: head{Type: "error"}, Code: code, Message: clip(msg)}}))
}

func (h *FilterHub) dropAskLocked(c *FilterConn, theirs uint64) {
	h.asks = slices.DeleteFunc(h.asks, func(a *openAsk) bool { return a.from == c && a.theirs == theirs })
}

// Asks is fw_asks of the person uid. For the person at the screen it also says
// that somebody is there; anyone else gets no question and changes nothing.
func (h *FilterHub) Asks(uid uint32) (bool, []fwAsk) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A "no" for the person who left goes out before a "yes" for the next.
	h.syncLocked()
	out := []fwAsk{}
	if !h.atScreen(uid) {
		return h.strict, out
	}
	now := h.cfg.Now()
	h.person, h.seen = uid, now
	h.tellLocked()
	h.armLocked()
	for _, a := range h.asks {
		q := a.fwAsk
		q.SecondsLeft = int((askLife - now.Sub(a.made) + time.Second - 1) / time.Second)
		out = append(out, q)
	}
	return h.strict, out
}

// Answer is fw_answer of the person uid. It gives the code of a refusal, or "".
// The question is taken out at once, so that only one answer counts.
func (h *FilterHub) Answer(uid uint32, id uint64, answer string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.syncLocked()
	if !h.atScreen(uid) {
		return CodeNotAtScreen
	}
	i := slices.IndexFunc(h.asks, func(a *openAsk) bool { return a.ID == id })
	if i < 0 || h.asks[i].from != h.current {
		return CodeGone
	}
	c := h.current
	waiting := 0
	for _, o := range c.queue {
		if o.kind == outAnswer {
			waiting++
		}
	}
	// A filter that does not read. The question stays.
	if waiting >= maxAsks {
		return CodeBusy
	}
	c.queue = append(c.queue, filterOut{kind: outAnswer,
		msgs: [][]byte{marshal(filterAnswerMsg{Type: filterAnswerType, Question: h.asks[i].theirs, Answer: answer})}})
	c.kick()
	h.asks = slices.Delete(h.asks, i, i+1)
	return ""
}

var askRefusals = map[string]string{
	CodeGone:        "the question has ended",
	CodeNotAtScreen: "only the person at the screen can answer",
	CodeBusy:        "the network filter does not take answers",
}

// fwQuestions answers fw_asks and fw_answer. They pass the floor and need a
// person, but no administrator: they read and end only what waits now. A rule
// for good goes by fw_change, which does.
func (h *Handler) fwQuestions(c *Conn, req Request) []byte {
	id := req.ID
	if h.cfg.Floor.Older {
		return errReply(id, CodeOlderThanBefore, "this build is older than one that ran before")
	}
	p, e := h.person(c.peer)
	if e != nil {
		return errOf(id, e)
	}
	hub := h.cfg.Filter
	if hub == nil {
		return errReply(id, CodeUnsupported, "this helper has no filter service")
	}
	if req.Op == OpFwAnswer {
		if code := hub.Answer(p.UID(), req.Question, req.Answer); code != "" {
			return errReply(id, code, askRefusals[code])
		}
		return marshal(head{ID: id, Type: "ok"})
	}
	strict, asks := hub.Asks(p.UID())
	m := fwAsksMsg{head: head{ID: id, Type: OpFwAsks}, Strict: strict, Asks: asks}
	out := marshal(m)
	// Names that grow in JSON: the newest wait for the next look.
	for len(out) > MaxNetReplyBytes && len(m.Asks) > 0 {
		m.Asks = m.Asks[:len(m.Asks)/2]
		out = marshal(m)
	}
	return out
}
