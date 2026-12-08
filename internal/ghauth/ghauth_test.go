package ghauth

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func fake(out string, err error, got *[]string) Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		*got = append([]string{name}, args...)
		return []byte(out), err
	}
}

func TestTokenSuccess(t *testing.T) {
	var got []string
	tok, err := Token(context.Background(), fake("  gho_abc\n", nil, &got))
	if err != nil {
		t.Fatal(err)
	}
	if tok != "gho_abc" {
		t.Errorf("token = %q", tok)
	}
	if want := []string{"gh", "auth", "token"}; !reflect.DeepEqual(got, want) {
		t.Errorf("command = %v, want %v", got, want)
	}
}

func TestTokenErrors(t *testing.T) {
	tests := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{"gh missing", "", &exec.Error{Name: "gh", Err: exec.ErrNotFound}, "install the GitHub CLI"},
		{"not logged in", "", errors.New("exit status 1: not logged in"), "gh auth login"},
		{"empty output", " \n", nil, "no token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			_, err := Token(context.Background(), fake(tt.out, tt.err, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if !strings.Contains(err.Error(), "gh auth login") {
				t.Errorf("error lacks remediation: %v", err)
			}
			if tt.err != nil && !errors.Is(err, tt.err) {
				t.Errorf("cause not wrapped: %v", err)
			}
		})
	}
}
