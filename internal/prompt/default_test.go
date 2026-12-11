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
		"needs human label":           "`labels` に `needs human` を",
		"unclear label":               "`labels` に `unclear description` を",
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
		"plan purpose heading":        "## 目的",
		"plan steps heading":          "## 手順",
		"plan numbered list":          "1. **何をするか**",
		"plan repo format":            "`owner/name`",
		"ordered work heading":        "### 順番のある仕事",
		"all stages up front":         "最初に全部の段を入れます",
		"waiting stage names target":  "どの sub-issue の PR のマージを待つか",
		"next step on resume":         "「次へ進んで」",
		"check merged before next":    "マージされたかを",
		"ci checks":                   "gh pr checks",
		"ci only for open prs":        "開いている PR への手直し",
		"no ci check for next step":   "この CI の確かめは要りません",
		"ci failed log":               "gh run view --log-failed",
		"no waiting for ci":           "`gh run watch` などで待たない",
		"plan non-goals heading":      "## この計画に入れないこと",
	}
	for name, want := range cases {
		if !strings.Contains(Default(), want) {
			t.Errorf("%s: default prompt lacks %q", name, want)
		}
	}
}

func TestDefaultDoesNotUseOldLabelNames(t *testing.T) {
	for _, old := range []string{"`labels` に `needs_human`", "unclear_description"} {
		if strings.Contains(Default(), old) {
			t.Errorf("default prompt still uses old label name %q", old)
		}
	}
}
