package firewall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func stageFilesIn(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, stagePrefix+"*"))
	return m
}

func TestDropStageDropsOnlyItsOwnersStage(t *testing.T) {
	s, _, _ := listsService(t)
	ctx := context.Background()
	if _, _, _, err := s.AddListPart(ctx, "a", 0, false, "Work", ListBlock, []string{"a.example"}); err != nil {
		t.Fatal(err)
	}
	s.DropStage("b")
	if !s.staging() || len(stageFilesIn(t, s.ListsDir)) != 1 {
		t.Fatal("another owner's drop touched the stage")
	}
	s.DropStage("a")
	if s.staging() || len(stageFilesIn(t, s.ListsDir)) != 0 {
		t.Fatal("the stage stays after its owner's drop")
	}
	// Negative: a later part of that owner is refused as a part without a start.
	_, _, _, err := s.AddListPart(ctx, "a", 1, true, "Work", ListBlock, []string{"b.example"})
	if err == nil || err.Error() != errStageGap.Error() {
		t.Fatalf("err %v", err)
	}
	if v, _ := s.View(); len(v.UserLists) != 0 {
		t.Fatalf("a list was saved: %+v", v.UserLists)
	}
	if _, err := os.Stat(s.ListsDir); err != nil {
		t.Fatal(err)
	}
}

func TestDropStageWithNoStageIsQuiet(t *testing.T) {
	s, _, _ := listsService(t)
	s.DropStage("a")
	s.DropStage("")
	if s.staging() {
		t.Fatal("a stage appeared")
	}
	done := make(chan struct{})
	go func() { s.DropStage("a"); close(done) }()
	s.DropStage("a")
	<-done
}
