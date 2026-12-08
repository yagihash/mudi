package repo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/ghauth"
)

func recorder(outs map[string]string, errs map[string]error, calls *[][]string) ghauth.Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, append([]string{name}, args...))
		return []byte(outs[name]), errs[name]
	}
}

func TestLocateUsesGhqRoot(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "github.com", "o", "n")
	if err := os.MkdirAll(filepath.Join(want, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	got, err := Locate(context.Background(), recorder(map[string]string{"ghq": " " + root + "\n"}, nil, &calls), "", "o", "n")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	if !reflect.DeepEqual(calls, [][]string{{"ghq", "root"}}) {
		t.Errorf("calls = %v", calls)
	}
}

func TestLocateExplicitRootSkipsGhqAndExistingCloneRunsNothing(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "github.com", "o", "n")
	if err := os.MkdirAll(filepath.Join(want, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	got, err := Locate(context.Background(), recorder(nil, nil, &calls), root, "o", "n")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if len(calls) != 0 {
		t.Errorf("calls = %v, want none", calls)
	}
}

func TestLocateClonesWhenMissing(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "github.com", "o", "n")
	var calls [][]string
	got, err := Locate(context.Background(), recorder(nil, nil, &calls), root, "o", "n")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if exp := [][]string{{"gh", "repo", "clone", "o/n", want}}; !reflect.DeepEqual(calls, exp) {
		t.Errorf("calls = %v, want %v", calls, exp)
	}
	if st, err := os.Stat(filepath.Dir(want)); err != nil || !st.IsDir() {
		t.Errorf("parent not created: %v", err)
	}
}

func TestLocateErrors(t *testing.T) {
	boom := errors.New("boom")
	t.Run("not a working tree", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "github.com", "o", "n")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var calls [][]string
		_, err := Locate(context.Background(), recorder(nil, nil, &calls), root, "o", "n")
		if err == nil || !strings.Contains(err.Error(), "not a git working tree") {
			t.Fatalf("err = %v", err)
		}
		if len(calls) != 0 {
			t.Errorf("calls = %v", calls)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("directory removed: %v", err)
		}
	})
	t.Run("ghq fails", func(t *testing.T) {
		var calls [][]string
		_, err := Locate(context.Background(), recorder(nil, map[string]error{"ghq": boom}, &calls), "", "o", "n")
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("ghq empty", func(t *testing.T) {
		var calls [][]string
		_, err := Locate(context.Background(), recorder(map[string]string{"ghq": "\n"}, nil, &calls), "", "o", "n")
		if err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("clone fails", func(t *testing.T) {
		var calls [][]string
		_, err := Locate(context.Background(), recorder(nil, map[string]error{"gh": boom}, &calls), t.TempDir(), "o", "n")
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("invalid name", func(t *testing.T) {
		for _, c := range [][2]string{{"o", "../x"}, {"o", "."}, {"o", ".."}, {".", "n"}, {"..", "n"}, {`o\x`, "n"}, {"o", `n\x`}, {"", "n"}, {"o", ""}, {"o/x", "n"}} {
			var calls [][]string
			_, err := Locate(context.Background(), recorder(nil, nil, &calls), t.TempDir(), c[0], c[1])
			if err == nil {
				t.Errorf("%q/%q: want error", c[0], c[1])
			}
			if len(calls) != 0 {
				t.Errorf("%q/%q: commands ran: %v", c[0], c[1], calls)
			}
		}
	})
	t.Run("stale directory mentions removal", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "github.com", "o", "n"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := Locate(context.Background(), recorder(nil, nil, new([][]string)), root, "o", "n")
		if err == nil || !strings.Contains(err.Error(), "delete the directory") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("nil runner does not panic", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "github.com", "o", "n", ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Locate(context.Background(), nil, root, "o", "n"); err != nil {
			t.Fatal(err)
		}
	})
}
