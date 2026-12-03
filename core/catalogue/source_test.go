package catalogue

import (
	"errors"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue/cattest"
)

const goodMail = `- id: cleanup.mail-attachments
  module: cleanup
  group: mail-attachments
  title: Mail attachments
  source: mail-attachments
  risk: review
  remove: trash
  owners: ["com.apple.mail"]
`

func TestSourceEntryLoads(t *testing.T) {
	c, err := Load(cattest.FS(goodMail), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	e, ok := c.Entry("cleanup.mail-attachments")
	if !ok || e.Source != SourceMailAttachments || len(e.Paths) != 0 || !e.NoPreselect {
		t.Fatalf("entry %+v", e)
	}
	if _, claimed := c.Claim([]string{"Library", "Mail", "V10", "x"}); claimed {
		t.Error("a source entry must claim no path")
	}
}

func TestSourceMisuseIsRefused(t *testing.T) {
	cases := map[string]struct{ from, to string }{
		"unknown source":   {"source: mail-attachments", "source: mail-everything"},
		"safe risk":        {"risk: review", "risk: safe"},
		"never-auto risk":  {"risk: review", "risk: never-auto"},
		"delete":           {"remove: trash", "remove: delete"},
		"command":          {"remove: trash", "remove: command"},
		"paths added":      {"source: mail-attachments", "source: mail-attachments\n  paths: [\"~/Library/Mail/x\"]"},
		"permanent delete": {"source: mail-attachments", "source: mail-attachments\n  can_delete_permanently: true"},
		"preselect":        {"source: mail-attachments", "source: mail-attachments\n  preselect: false"},
		"root scope":       {"source: mail-attachments", "source: mail-attachments\n  scope: root"},
		"min age":          {"source: mail-attachments", "source: mail-attachments\n  min_age_days: 3"},
		"kind":             {"source: mail-attachments", "source: mail-attachments\n  kind: file"},
		"wrong group":      {"group: mail-attachments", "group: user-caches"},
		"wrong owner":      {`owners: ["com.apple.mail"]`, `owners: ["com.example.other"]`},
		"extra owner":      {`owners: ["com.apple.mail"]`, `owners: ["com.apple.mail", "com.example.other"]`},
		"no owner":         {`  owners: ["com.apple.mail"]` + "\n", ""},
		"tool":             {"source: mail-attachments", "source: mail-attachments\n  tool: git"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(goodMail, c.from) {
				t.Fatalf("test bug: %q not in the entry", c.from)
			}
			_, err := Load(cattest.FS(strings.Replace(goodMail, c.from, c.to, 1)), allowAll())
			if err == nil {
				t.Fatal("misuse was accepted")
			}
		})
	}
}

func TestSourceErrorIsErrSource(t *testing.T) {
	_, err := Load(cattest.FS(strings.Replace(goodMail, "risk: review", "risk: safe", 1)), allowAll())
	if !errors.Is(err, ErrSource) {
		t.Fatalf("err = %v, want ErrSource", err)
	}
}

func TestSourceTwiceAndGroupSquatting(t *testing.T) {
	two := goodMail + strings.Replace(goodMail, "cleanup.mail-attachments", "cleanup.mail-attachments-2", 1)
	if _, err := Load(cattest.FS(two), allowAll()); !errors.Is(err, ErrSource) {
		t.Fatalf("two entries of one source: err = %v", err)
	}
	// An ordinary entry may not sit in a source's group: the group would then
	// hold items that code did not vet.
	squat := `- id: x.cache
  module: cleanup
  group: language-files
  title: X
  paths: ["~/Library/Caches/x"]
  risk: safe
  remove: delete
`
	if _, err := Load(cattest.FS(squat), allowAll()); !errors.Is(err, ErrSource) {
		t.Fatalf("an ordinary entry in a source group: err = %v", err)
	}
}

func TestBuiltinSourceEntries(t *testing.T) {
	c := builtin(t)
	for _, s := range []string{SourceMailAttachments, SourceLanguageFiles, SourceBrokenPrefs, SourcePhotosCaches} {
		e, ok := c.Entry("cleanup." + s)
		if !ok || e.Source != s || e.Risk != RiskReview || e.Remove != RemoveTrash || e.CanDeletePermanently || len(e.Paths) != 0 {
			t.Errorf("%s: %+v", s, e)
		}
	}
}
