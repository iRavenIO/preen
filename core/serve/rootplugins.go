package serve

import (
	"slices"
	"strings"

	"github.com/iRavenIO/preen/core/scanner"
)

// The plug-ins of /Library are listed twice while a helper is ready: by the
// person's scan, as rows that need it, and by the root part, as rows that can be
// planned. The person's rows wait for the end of the root part, and only those
// the root part did not list are shown.

type heldRow struct {
	it   scanner.Item
	body itemBody
}

// heldPlugin keeps a row of a plug-in of /Library back, when the root part of
// this scan lists plug-ins.
func (rs *rootScan) heldPlugin(it scanner.Item, body itemBody) bool {
	if rs == nil || it.Module != scanner.ExtensionsModule ||
		!containsString(rs.mods, scanner.ExtensionsModule) || !strings.HasPrefix(it.Path, "/Library/") {
		return false
	}
	rs.plugMu.Lock()
	defer rs.plugMu.Unlock()
	rs.plugins = append(rs.plugins, heldRow{it, body})
	return true
}

// flushRootPlugins sends the rows held back that the root part did not list,
// and takes the others out of the person's group, so that each plug-in is
// shown and counted once.
func (s *server) flushRootPlugins(reqID string, done *scanDoneEvent, rs *rootScan) {
	if rs == nil {
		return
	}
	listed := map[string]bool{}
	rs.sess.mu.Lock()
	for _, it := range rs.sess.items {
		listed[it.path] = true
	}
	rs.sess.mu.Unlock()
	rs.plugMu.Lock()
	held := rs.plugins
	rs.plugins = nil
	rs.plugMu.Unlock()
	for _, h := range held {
		if !listed[h.it.Path] {
			s.send(itemEvent{Type: "item", RequestID: reqID, Item: h.body})
			continue
		}
		// A row that can never be removed was not counted.
		if neverCleanable(h.it.Blocked) {
			continue
		}
		for i := range done.Groups {
			if g := &done.Groups[i]; g.ID == h.it.Group {
				g.Items--
				g.Size -= h.it.CountedSize()
			}
		}
	}
}

// dropDoubleOthers takes out the person's count of another user's plug-ins when
// the root part lists plug-ins: it counts them itself.
func dropDoubleOthers(done *scanDoneEvent, rs *rootScan, ok bool) {
	if rs == nil || !ok || !containsString(rs.mods, scanner.ExtensionsModule) {
		return
	}
	done.Notes = slices.DeleteFunc(done.Notes, func(n noteBody) bool {
		return n.Reason == scanner.ReasonOtherUser && strings.HasPrefix(n.Rule, scanner.ExtensionsModule+".")
	})
}
