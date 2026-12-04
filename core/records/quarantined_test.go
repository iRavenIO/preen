package records

import "testing"

func TestQuarantinedIsAStateAndCountedOnItsOwn(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append(Record{Plan: "p", Item: "i", Path: "/x", State: Quarantined, Reason: "quarantined"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{Plan: "p", Quarantined: 2, Skipped: 1}); err != nil {
		t.Fatal(err)
	}
	var runs []Run
	_ = s.ReadEntries(func(e Entry) error {
		if e.Run != nil {
			runs = append(runs, *e.Run)
		}
		return nil
	})
	if len(runs) != 1 || runs[0].Quarantined != 2 || runs[0].Skipped != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	if err := s.Append(Record{Plan: "p", Item: "i", Path: "/x", State: "bogus"}); err == nil {
		t.Error("an unknown state was accepted")
	}
}
