package result

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// streamLine is the result line of a session whose structured output is out.
func streamLine(t *testing.T, out any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "session_id": "s", "structured_output": out})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func doneWith(comment string) map[string]any {
	return map[string]any{"status": "done", "outcome": "commented", "comment": comment}
}

func subIssueWith(title, body string) map[string]any {
	return map[string]any{"status": "sub_issues", "sub_issues": []map[string]string{{"title": "ok", "body": "ok"}, {"title": title, "body": body}}}
}

// The numbers are GitHub's 65,536 less what mudi adds: a blank line and
// "<!-- mudi:done:" or "<!-- mudi:sub:", 32 hex digits and " -->".
func TestLimitsLeaveRoomForTheMark(t *testing.T) {
	if MaxComment != 65536-53 || MaxSubIssueBody != 65536-52 || MaxSubIssueTitle != 256 {
		t.Errorf("limits = %d, %d, %d", MaxComment, MaxSubIssueBody, MaxSubIssueTitle)
	}
}

// A text of exactly the limit is taken, also when its characters take several
// bytes each (GitHub counts characters) and whatever newlines end it (they are
// cut before it is written).
func TestParseStreamLineTakesTextsOfTheLimit(t *testing.T) {
	for name, out := range map[string]any{
		"comment":                 doneWith(strings.Repeat("a", MaxComment)),
		"comment of wide chars":   doneWith(strings.Repeat("あ", MaxComment)),
		"comment with newlines":   doneWith(strings.Repeat("a", MaxComment) + "\n\n\n"),
		"sub-issue title":         subIssueWith(strings.Repeat("a", MaxSubIssueTitle), "b"),
		"sub-issue title, wide":   subIssueWith(strings.Repeat("題", MaxSubIssueTitle), "b"),
		"sub-issue body":          subIssueWith("t", strings.Repeat("a", MaxSubIssueBody)),
		"sub-issue body, wide":    subIssueWith("t", strings.Repeat("あ", MaxSubIssueBody)),
		"sub-issue body, newline": subIssueWith("t", strings.Repeat("a", MaxSubIssueBody)+"\n"),
		// Shown on mudi's screen only, so it has no limit.
		"long question": map[string]any{"status": "question", "question": strings.Repeat("a", 2*maxGitHubBody)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseStreamLine(streamLine(t, out)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// One character more would be refused by GitHub every time it is sent, so it
// is refused here, with a reason that names the text and both numbers.
func TestParseStreamLineRefusesTextsOverTheLimit(t *testing.T) {
	tests := []struct {
		name string
		out  any
		want []string
	}{
		{"comment", doneWith(strings.Repeat("a", MaxComment+1)), []string{"comment", strconv.Itoa(MaxComment + 1), strconv.Itoa(MaxComment)}},
		{"comment of wide chars", doneWith(strings.Repeat("あ", MaxComment+1)), []string{"comment", strconv.Itoa(MaxComment + 1)}},
		{"sub-issue title", subIssueWith(strings.Repeat("a", MaxSubIssueTitle+1), "b"), []string{"sub_issues[1] title", "257", "256"}},
		{"sub-issue body", subIssueWith("t", strings.Repeat("a", MaxSubIssueBody+1)), []string{"sub_issues[1] body", strconv.Itoa(MaxSubIssueBody + 1), strconv.Itoa(MaxSubIssueBody)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseStreamLine(streamLine(t, tt.out))
			if err == nil {
				t.Fatalf("want an error, got a %T", res)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			// The error goes to the record and the session log: it must stay short.
			if len(err.Error()) > 200 {
				t.Errorf("error is %d bytes long", len(err.Error()))
			}
		})
	}
}

// Parse reads the records saved before as well (session.decodeResult). One
// with a text over the limit, saved by a mudi that did not check, still loads.
func TestParseDoesNotCheckSizes(t *testing.T) {
	for name, out := range map[string]any{
		"comment":         doneWith(strings.Repeat("a", MaxComment+1)),
		"sub-issue title": subIssueWith(strings.Repeat("a", MaxSubIssueTitle+1), "b"),
		"sub-issue body":  subIssueWith("t", strings.Repeat("a", MaxSubIssueBody+1)),
	} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Parse(b); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The schema tells Claude the limits, so that a result is seldom refused for
// its size, and a session that is run again after such a refusal can know why.
// It gives the long ones as a round number, which is not above the ones
// enforced here: a text the schema allows is never refused for its size.
func TestSchemaNamesTheLimits(t *testing.T) {
	const round = 65000
	if round > MaxComment || round > MaxSubIssueBody {
		t.Fatalf("the schema says %d, more than the limits %d and %d", round, MaxComment, MaxSubIssueBody)
	}
	var s struct {
		Properties struct {
			Comment   struct{ Description string }
			SubIssues struct {
				Items struct {
					Properties struct {
						Title, Body struct{ Description string }
					}
				}
			} `json:"sub_issues"`
		}
	}
	if err := json.Unmarshal([]byte(Schema()), &s); err != nil {
		t.Fatal(err)
	}
	sub := s.Properties.SubIssues.Items.Properties
	for name, c := range map[string][2]string{
		"comment":         {s.Properties.Comment.Description, "65,000 characters"},
		"sub-issue title": {sub.Title.Description, strconv.Itoa(MaxSubIssueTitle) + " characters"},
		"sub-issue body":  {sub.Body.Description, "65,000 characters"},
	} {
		if !strings.Contains(c[0], c[1]) {
			t.Errorf("the description of the %s is %q, without %q", name, c[0], c[1])
		}
	}
}
