package startup

import "testing"

// The shape is the one launchd's map has on a real Mac: each helper id is a
// key whose value names the app, and next to it "version.<id>" holds the
// version of that app.
func realShapeMap() map[string]string {
	return map[string]string{
		"com.grammarly.ProjectLlama.LoginHelper":         "com.grammarly.ProjectLlama",
		"version.com.grammarly.ProjectLlama.LoginHelper": "1.17.1.0",
		"com.linguee.DeepLLauncher":                      "com.linguee.DeepLCopyTranslator",
		"version.com.linguee.DeepLLauncher":              "332521",
		"version.com.docker.helper":                      "80466",
		"com.wireguard.macos.login-item-helper":          "com.wireguard.macos",
		"version.com.wireguard.macos.login-item-helper":  "26",
	}
}

func TestVersionEntriesAreNotHelpers(t *testing.T) {
	r := splitRecords(realShapeMap(), 0)
	if len(r.Records) != 3 {
		t.Fatalf("records: %v", r.Records)
	}
	for k := range r.Records {
		if len(k) >= 8 && k[:8] == "version." {
			t.Errorf("version entry kept as a record: %s", k)
		}
	}
	if r.Versions["com.grammarly.ProjectLlama.LoginHelper"] != "1.17.1.0" || len(r.Versions) != 4 {
		t.Errorf("versions: %v", r.Versions)
	}
}

func TestVersionPrefixWithAnAppValueIsAHelper(t *testing.T) {
	r := splitRecords(map[string]string{"version.example.helper": "com.example.app"}, 0)
	if len(r.Records) != 1 || len(r.Versions) != 0 {
		t.Errorf("records %v versions %v", r.Records, r.Versions)
	}
}

func TestVersionEntryWithoutHelperIsCounted(t *testing.T) {
	r := splitRecords(realShapeMap(), 0)
	// com.docker.helper has a version entry and no record and no bundle.
	if n := versionsWithoutHelper(r, nil); n != 1 {
		t.Errorf("without helper: %d", n)
	}
	if n := versionsWithoutHelper(r, []helperItem{{ID: "com.docker.helper"}}); n != 0 {
		t.Errorf("with a helper bundle: %d", n)
	}
}

func TestRowsHaveNoVersionRows(t *testing.T) {
	w := newWorld()
	w.in.Records = splitRecords(realShapeMap(), 0)
	rows := w.rows()
	seen := 0
	for _, r := range rows {
		if r.Kind != KindLoginHelper {
			continue
		}
		seen++
		if len(r.Label) >= 8 && r.Label[:8] == "version." {
			t.Errorf("row named by a version entry: %s", r.Label)
		}
	}
	if seen != 3 {
		t.Errorf("login helper rows: %d", seen)
	}
}
