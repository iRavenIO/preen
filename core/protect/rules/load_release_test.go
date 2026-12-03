//go:build !preentest

package rules

import "testing"

// A release build reads Apple's folder and no other.
func TestLoadXProtectReleaseRefusesOtherFolders(t *testing.T) {
	set, st, err := LoadXProtect(fixtureDir(t))
	if err == nil || st.Rules != 0 || set.hasMatch(Facts{Size: 14, Head: []byte("fixture-marker")}) {
		t.Errorf("a folder other than XProtectDir was read: %v %+v", err, st)
	}
}
