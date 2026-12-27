package serve

import (
	"context"

	"github.com/iRavenIO/preen/core/vitals"
)

// vitalsReader takes one reading of the menu bar figures. The real one is
// *vitals.Reader; tests put a fake in the server's vit field.
type vitalsReader interface {
	Read(ctx context.Context, opts vitals.Options) (vitals.Reading, error)
}

// vitalsEvent answers a vitals request. The reading is embedded, so its
// sections memory, disk, cpu, battery, trash and network are top-level keys.
type vitalsEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	vitals.Reading
}

// vitalsFailedText is what the client sees when the figures could not be
// read. The raw error goes to the diagnostics only: it can hold a path.
const vitalsFailedText = "the figures could not be read"

// vitals answers with one reading of the figures. It reads only and changes
// nothing on the Mac. The server keeps one reader for its whole life, so the
// CPU and network figures are measured between two requests; vitMu lets one
// request at a time use it.
func (s *server) vitals(req request) {
	ctx, ok := s.start(req.RequestID, "vitals")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		home, err := s.home()
		var rd vitals.Reading
		if err == nil {
			type result struct {
				rd  vitals.Reading
				err error
			}
			done := make(chan result, 1)
			// The reading runs on its own goroutine, which ends with the reading,
			// so that a cancel is answered while the reader is still busy.
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.vitMu.Lock()
				r, rerr := s.vit.Read(ctx, vitals.Options{Home: home, Trash: req.Trash})
				s.vitMu.Unlock()
				done <- result{r, rerr}
			}()
			select {
			case r := <-done:
				rd, err = r.rd, r.err
			case <-ctx.Done():
				s.finish(id)
				s.sendError(id, codeCancelled, "the request was cancelled")
				return
			}
		}
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case err != nil && stopped:
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.diag("vitals: %v", err)
			s.sendError(id, codeVitalsFailed, vitalsFailedText)
			return
		}
		s.send(vitalsEvent{Type: "vitals", RequestID: id, Reading: rd})
	}()
}
