package prompt

import (
	"strings"
	"testing"
)

func TestSystemNamesEveryStatus(t *testing.T) {
	for _, status := range []string{"question", "sub_issues", "done"} {
		if !strings.Contains(System(), `"status": "`+status+`"`) {
			t.Errorf("system prompt does not describe status %q", status)
		}
	}
}
