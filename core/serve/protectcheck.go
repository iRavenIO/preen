package serve

import (
	"context"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// protectCheckPath checks one file or folder. A test replaces it.
var protectCheckPath = scan.CheckPath

// protectCheck checks the file, folder or app the client names, and keeps the
// answer as a scan of its own, as protectFile does. It only reads.
func (s *server) protectCheck(req request) {
	if !scan.ValidPath(req.Path) {
		s.sendError(req.RequestID, codeBadRequest, protectBadPathText)
		return
	}
	s.protectSession(req, "protect_check", func(ctx context.Context, o scan.Options) (scan.Result, error) {
		return protectCheckPath(ctx, o, req.Path)
	})
}
