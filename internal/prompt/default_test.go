package prompt

import (
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/session"
)

func TestDefaultCoversEveryBehavior(t *testing.T) {
	cases := map[string]string{
		"needs_human outcome":                       "needs_human",
		"unclear outcome":                           "`unclear`:",
		"needs human label":                         "`labels` に `needs human` を",
		"unclear label":                             "`labels` に `unclear description` を",
		"sub_issues status":                         `"status": "sub_issues"`,
		"question status":                           `"status": "question"`,
		"done status":                               `"status": "done"`,
		"plan flag":                                 `"plan": true`,
		"prs_opened":                                "prs_opened",
		"commented":                                 "commented",
		"clone location":                            "repos/<owner>/<name>",
		"closes the sub-issue":                      "Closes <",
		"pr skill":                                  "/pr",
		"no writes to the issue repo":               "管理用リポジトリには書き込まない",
		"japanese":                                  "日本語",
		"fix heading":                               launch.FixHeading,
		"policy heading":                            launch.PolicyHeading,
		"restart heading":                           launch.RestartHeading,
		"restart reads what is there":               "この issue のコメントと、すでにある sub-issue と PR の状態を `gh` で読んでから",
		"restart goes beyond the issue body":        "issue の本文に書かれていないことでも従います",
		"no browser":                                "ブラウザは開きません",
		"no summary comment":                        "まとめのコメントは書きません",
		"plan purpose heading":                      "## 目的",
		"plan steps heading":                        "## 手順",
		"plan numbered list":                        "1. **何をするか**",
		"plan repo format":                          "`owner/name`",
		"ordered work heading":                      "### 順番のある仕事",
		"all stages up front":                       "最初に全部の段を入れます",
		"waiting stage names target":                "どの sub-issue の PR のマージを待つか",
		"next step on resume":                       "「次へ進んで」",
		"check merged before next":                  "マージされたかを",
		"ci checks":                                 "gh pr checks",
		"ci only for open prs":                      "開いている PR への手直し",
		"no waiting for ci":                         "`gh run watch` などで待たない",
		"plan non-goals heading":                    "## この計画に入れないこと",
		"question as an ending":                     "**ユーザーに確かめる**",
		"question when the answer matters":          "答えによって作るものが変わり",
		"question at any stage":                     "sub-issue を作ったあとでも、手直しの途中でも、いつでも使えます",
		"follow-up heading":                         session.FollowUpHeading,
		"follow-up reply as question":               "答えるだけで足りるなら、`status: question` で答えます",
		"commented is a record":                     "issue に記録として残すべき調査結果",
		"commented is not a reply":                  "ユーザーの問いかけへの返事や相談、確認には使わず",
		"needs_human is outside mudi":               "mudi の外で人が動く必要がある",
		"unclear fix asks":                          "そのとおりには直せないときは",
		"stuck after sub-issues":                    "実装の途中で行き詰まったら、状況と選択肢を `status: question` で返します",
		"check pr state before push":                "gh pr view <PR> --json state",
		"no push to merged pr":                      "その PR のブランチには push しません",
		"ask before sub-issues on a closed issue":   "この issue がもう閉じられているとき、",
		"sub-issues at any stage heading":           "### あとから sub-issue を足す",
		"sub-issues at any stage":                   "どの段階でも、新しい PR が要るとわかったら",
		"sub-issues on request":                     "「sub-issue を切って」と頼んだときも",
		"check existing sub-issues":                 "すでにある sub-issue を `gh` で読んで確かめます",
		"only the new sub-issues":                   "これから足す sub-issue だけを入れます",
		"sub-issues without a PR end as prs_opened": "その PR をこの実行では立てずに終えるとき",
		"one to one heading":                        "### sub-issue と PR は 1 対 1",
		"one pr per sub-issue":                      "1 つの sub-issue に PR は 1 つ、1 つの PR が閉じる sub-issue は 1 つです",
		"closes only its own":                       "その PR の sub-issue だけを書きます",
		"per pr not per repo":                       "リポジトリごとに 1 つ、ではなく、PR ごとに 1 つです",
		"waiting for":                               "何を待っているかを `waiting_for` に短く書きます",
	}
	for name, want := range cases {
		if !strings.Contains(Default(), want) {
			t.Errorf("%s: default prompt lacks %q", name, want)
		}
	}
}

// Sub-issues may be added at any stage, so the prompt must not read as if
// they come only once, at the start.
func TestDefaultDoesNotLimitSubIssuesToTheStart(t *testing.T) {
	for _, old := range []string{"sub-issue の案も返さず", "新しい sub-issue は要りません", "この場合に限り"} {
		if strings.Contains(Default(), old) {
			t.Errorf("default prompt still says %q", old)
		}
	}
}

func TestDefaultDoesNotReadOnePRPerRepository(t *testing.T) {
	if strings.Contains(Default(), "作業するリポジトリごとに 1 つ") {
		t.Error("default prompt still says one pull request per repository")
	}
}

func TestDefaultDoesNotUseOldLabelNames(t *testing.T) {
	for _, old := range []string{"`labels` に `needs_human`", "unclear_description"} {
		if strings.Contains(Default(), old) {
			t.Errorf("default prompt still uses old label name %q", old)
		}
	}
}

func TestDefaultDraftCoversWhatMudiSendsAndExpects(t *testing.T) {
	for name, want := range map[string]string{
		"request heading": launch.DraftRequestHeading,
		"revise heading":  launch.DraftReviseHeading,
		"question":        `"status": "question"`,
		"draft":           `"status": "draft"`,
		"assumptions":     "`assumptions`",
		"tool":            "github_get",
		"goal":            "## ゴール",
		"where":           "## 作業先リポジトリ",
		"done when":       "## 完了条件",
		"unrelated work":  "互いに関係しない仕事",
	} {
		if !strings.Contains(DefaultDraft(), want) {
			t.Errorf("%s: the draft prompt lacks %q", name, want)
		}
	}
	for _, private := range []string{"yagihash", "mudi/parent", "/code-review"} {
		if strings.Contains(DefaultDraft(), private) {
			t.Errorf("the draft prompt names %q, which is one user's own", private)
		}
	}
}
