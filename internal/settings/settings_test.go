package settings

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestSettings(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "goql")
	dir := filepath.Join(parent, "com.example.a")
	if err := Create(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(dir); err != nil || len(got) != 0 {
		t.Errorf("without a file: got %v, %v", got, err)
	}
	for _, want := range []map[string]string{{"a": "1"}, {"a": "2", "b": "x"}} {
		if err := Save(dir, want); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(dir); err != nil || !maps.Equal(got, want) {
			t.Errorf("got %v, %v, want %v", got, err, want)
		}
	}
	if err := Change(dir, "a", "3"); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(dir); err != nil || !maps.Equal(got, map[string]string{"a": "3", "b": "x"}) {
		t.Errorf("after a change: got %v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Change(dir, "a", "1"); err == nil {
		t.Error("changed an invalid file")
	}
	if _, err := Load(dir); err == nil {
		t.Error("no error for an invalid file")
	}
	for range 2 { // the second time there's nothing to remove
		if err := Remove(dir); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(parent); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the empty parent wasn't removed: %v", err)
	}
}

func TestValue(t *testing.T) {
	s := Setting{Name: "a", Default: "x", Values: []string{"x", "y"}}
	for _, tc := range []struct {
		chosen map[string]string
		want   string
	}{
		{nil, "x"},
		{map[string]string{"a": "y"}, "y"},
		{map[string]string{"a": "z"}, "x"},
		{map[string]string{"b": "y"}, "x"},
	} {
		if got := s.Value(tc.chosen); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.chosen, got, tc.want)
		}
	}
}

func TestDirRejectsPaths(t *testing.T) {
	for _, id := range []string{"", ".", "..", "a", "../com.example", "com.example/../b", "com..example"} {
		if dir, err := Dir(id); err == nil {
			t.Errorf("Dir(%q) = %q, want an error", id, dir)
		}
	}
	if _, err := Dir("com.example.My-App"); err != nil {
		t.Error(err)
	}
}
