package prompt

import (
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/launch"
)

func TestDefaultCoversEveryBehavior(t *testing.T) {
	cases := map[string]string{
		"needs_human outcome":         "needs_human",
		"unclear outcome":             "`unclear`:",
		"unclear label":               "unclear_description",
		"sub_issues status":           `"status": "sub_issues"`,
		"question status":             `"status": "question"`,
		"done status":                 `"status": "done"`,
		"plan flag":                   `"plan": true`,
		"prs_opened":                  "prs_opened",
		"commented":                   "commented",
		"clone location":              "repos/<owner>/<name>",
		"closes the sub-issue":        "Closes <",
		"pr skill":                    "/pr",
		"no writes to the issue repo": "管理用リポジトリには書き込まない",
		"japanese":                    "日本語",
		"fix heading":                 launch.FixHeading,
		"policy heading":              launch.PolicyHeading,
		"no browser":                  "ブラウザは開きません",
		"no summary comment":          "まとめのコメントは書きません",
	}
	for name, want := range cases {
		if !strings.Contains(Default(), want) {
			t.Errorf("%s: default prompt lacks %q", name, want)
		}
	}
}
