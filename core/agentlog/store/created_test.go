package store

import (
	"encoding/json"
	"slices"
	"testing"
)

// A record without the paths made new still loads, and one with them keeps them.
func TestOldRecordsOfActionsLoad(t *testing.T) {
	var old, new line
	for b, to := range map[string]*line{
		`{"k":"a","at":1,"id":"x","a":{"id":"x","agent":"A","session":"s","kind":"file_change","tool":"Write","target":"/w/a","result":"done"}}`: &old,
		`{"k":"a","at":1,"id":"x","a":{"id":"x","agent":"A","session":"s","kind":"file_change","result":"done","created":["/w/a"]}}`:             &new,
	} {
		if err := json.Unmarshal([]byte(b), to); err != nil || to.A == nil {
			t.Fatal(err)
		}
	}
	if old.A.Target != "/w/a" || old.A.Created != nil || !slices.Equal(new.A.Created, []string{"/w/a"}) {
		t.Errorf("%+v %+v", old.A, new.A)
	}
}
