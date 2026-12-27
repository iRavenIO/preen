package agentcheck

import (
	"slices"
	"testing"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

func TestShippedActionRules(t *testing.T) {
	d := loadData(t)
	w := look.NewWords(d.Look)
	for text, want := range map[string]string{
		"terraform destroy -auto-approve": "infra.terraform-destroy",
		"gh repo delete owner/name --yes": "github.repo-delete",
		"npm publish --access public":     "package.publish",
		"npm publish --dry-run":           "",
		"npm publish --dry-run=true":      "",
		"npm publish --dry-run=false":     "package.publish",
		"tofu apply -destroy":             "infra.terraform-apply-destroy",
		"terraform plan":                  "",
	} {
		marks := look.Judge(look.Input{Kind: "command", Text: text, Project: "/h/p", Home: "/h", Words: w})
		if got := slices.ContainsFunc(marks, func(m look.Mark) bool { return m.Rule == want }); got != (want != "") || want == "" && len(marks) != 0 {
			t.Errorf("%q: %+v", text, marks)
		}
	}
}
