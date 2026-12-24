package sessionlog

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/result"
)

// A result with a text too long for GitHub fails the run when it is read
// (result.ParseStreamLine), so it is a failed result here as well: it is not
// shown as what the session ended with, next to the failure of the record.
func TestFromStreamSkipsAResultTooLongForGitHub(t *testing.T) {
	long := res(`{"status":"done","outcome":"commented","comment":"` + strings.Repeat("a", result.MaxComment+1) + `"}`)
	short := res(`{"status":"done","outcome":"commented","comment":"short"}`)
	got := FromStream(strings.NewReader(long+"\n"+short), nil)
	if want := []Entry{{Kind: Done, Text: "commented: short"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %d entries, want only the result that fits", len(got))
	}
}
