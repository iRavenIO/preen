package procs

import "testing"

func TestIsUserApp(t *testing.T) {
	for exe, want := range map[string]bool{
		"/Applications/Safari.app/Contents/MacOS/Safari":                                                              true,
		"/Applications/Firefox Developer Edition.app/Contents/MacOS/firefox":                                          true,
		"/System/Volumes/Preboot/Cryptexes/App/System/Applications/Safari.app/Contents/MacOS/Safari":                  true,
		"/Users/x/Applications/Tool.app/Contents/MacOS/tool":                                                          true,
		"/System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter":                                 false,
		"/System/Library/PrivateFrameworks/AuthKit.framework/Support/amsaccountsd":                                    false,
		"/usr/libexec/itunescloudd":                                                                                   false,
		"/Applications/Xcode.app/Contents/SharedFrameworks/X.framework/Versions/A/XPCServices/Y.xpc/Contents/MacOS/Y": true,
		"": false,
	} {
		if got := IsUserApp(exe); got != want {
			t.Errorf("IsUserApp(%q) = %v, want %v", exe, got, want)
		}
	}
}

func TestSetIsBackground(t *testing.T) {
	s := NewSet(Snap{Procs: []Process{
		{PID: 1, Exe: "/Applications/Notes.app/Contents/MacOS/Notes", BundleIDs: []string{"com.example.notes"}},
		{PID: 2, Exe: "/usr/libexec/amsaccountsd", BundleIDs: []string{"com.example.ams"}},
		// An app and a helper under one id: the app wins.
		{PID: 3, Exe: "/usr/libexec/mixed", BundleIDs: []string{"com.example.mixed"}},
		{PID: 4, Exe: "/Applications/Mixed.app/Contents/MacOS/Mixed", BundleIDs: []string{"com.example.mixed"}},
	}})
	for owner, want := range map[string]bool{
		"com.example.notes":         false,
		"com.example.ams":           true,
		"com.example.mixed":         false,
		"/usr/libexec/amsaccountsd": true,
		"com.example.unknown":       false, // not running: never called a background process
	} {
		if got := s.IsBackground(owner); got != want {
			t.Errorf("IsBackground(%q) = %v, want %v", owner, got, want)
		}
	}
}
