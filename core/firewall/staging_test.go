package firewall

import (
	"context"
	"path/filepath"
	"testing"
)

// A part handled after the connection closed makes no stage.
func TestAPartOfAClosedConnectionMakesNoStage(t *testing.T) {
	s, _ := newService(t)
	s.ListsDir = filepath.Join(filepath.Dir(s.Path), "own")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := s.AddListPart(ctx, "o", 0, false, "mine", ListBlock, []string{"a.example"}); err == nil || s.staging() {
		t.Errorf("err %v, staging %v", err, s.staging())
	}
}
