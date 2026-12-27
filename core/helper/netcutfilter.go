package helper

import "time"

// The filter's side of a cut. A filter that knows cuts says cuts_ready after its
// hello; one of an older build never does and gets nothing of this.

const (
	opCutsReady = "cuts_ready"
	opCutCheck  = "cut_check"

	// cutsPart is how many processes one "cuts" message holds.
	cutsPart = 1000
	// maxCutChecks is how many cut_check the hub answers in one second, and
	// maxCutAnswers how many answers wait for a filter that does not read.
	maxCutChecks  = 1000
	maxCutAnswers = 256
)

type filterCutsMsg struct {
	Type     string      `json:"type"`
	Revision uint64      `json:"revision"`
	Part     int         `json:"part"`
	Last     bool        `json:"last"`
	Procs    []filterCut `json:"procs"`
}

type filterCutAnswerMsg struct {
	Type    string `json:"type"`
	ID      uint64 `json:"id"`
	PID     int    `json:"pid"`
	Version uint32 `json:"version"`
	Cut     bool   `json:"cut"`
}

type filterCutErrorMsg struct {
	errorMsg
	Check uint64 `json:"check"`
}

func (h *FilterHub) setCutter(c *Cutter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cutter = c
}

// cutsReady says whether a filter that can cut is running.
func (h *FilterHub) cutsReady() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.current
	return c != nil && c.hello && !c.closed && c.cuts && c.state == FilterOn
}

// setCuts takes the list of what is cut. A list that differs gets the next
// revision and goes to the filter.
func (h *FilterHub) setCuts(list []filterCut) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(list) == len(h.cutList) {
		same := true
		for i := range list {
			same = same && list[i] == h.cutList[i]
		}
		if same {
			return
		}
	}
	h.cutList = list
	h.cutRevision++
	if c := h.current; c != nil {
		h.pushCutsLocked(c)
	}
}

// pushCutsLocked puts the whole list in line. One still waiting is out of date.
func (h *FilterHub) pushCutsLocked(c *FilterConn) {
	if !c.cuts || c.replaced || c.closed {
		return
	}
	kept := c.queue[:0]
	for _, o := range c.queue {
		if o.kind != outCuts {
			kept = append(kept, o)
		}
	}
	c.queue = kept
	var msgs [][]byte
	for part := 0; ; part++ {
		from := part * cutsPart
		to := min(from+cutsPart, len(h.cutList))
		last := to == len(h.cutList)
		msgs = append(msgs, marshal(filterCutsMsg{Type: "cuts", Revision: h.cutRevision, Part: part, Last: last,
			Procs: append([]filterCut{}, h.cutList[from:to]...)}))
		if last {
			break
		}
	}
	c.queue = append(c.queue, filterOut{kind: outCuts, msgs: msgs})
	c.kick()
}

// Jumps says that a message need not wait for those before it: a connection is
// held while its cut_check waits, and a batch of records can take long to
// write.
func (c *FilterConn) Jumps(raw []byte) bool {
	req, err := decodeFilter(raw)
	return err == nil && req.op == opCutCheck
}

// check answers one cut_check. It is called without h.mu, which the cutter
// takes under its own.
func (c *FilterConn) check(req filterRequest) {
	h := c.h
	h.mu.Lock()
	now := h.cfg.Now()
	if now.Sub(c.checksFrom) >= time.Second {
		c.checksFrom, c.checks = now, 0
	}
	c.checks++
	if c.checks > maxCutChecks {
		c.replyLocked(marshal(filterCutErrorMsg{Check: req.check,
			errorMsg: errorMsg{head: head{Type: "error"}, Code: CodeBusy, Message: "too many checks"}}))
		h.mu.Unlock()
		return
	}
	cutter := h.cutter
	h.mu.Unlock()
	cut := cutter != nil && cutter.Check(req.pid, req.version)
	h.mu.Lock()
	defer h.mu.Unlock()
	waiting := 0
	for _, o := range c.queue {
		if o.kind == outCut {
			waiting++
		}
	}
	if c.closed || waiting >= maxCutAnswers {
		return
	}
	c.queue = append(c.queue, filterOut{kind: outCut, msgs: [][]byte{marshal(filterCutAnswerMsg{Type: "cut_answer",
		ID: req.check, PID: req.pid, Version: req.version, Cut: cut})}})
	c.kick()
}
