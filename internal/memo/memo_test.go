// SPDX-License-Identifier: MIT

package memo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKeepsAndFinds(t *testing.T) {
	s, got := At(t.TempDir(), "m"), ""
	k := s.Key("a", 1)
	if s.Get(k, &got) {
		t.Error("found something in an empty store")
	}
	s.Put(k, "yes", func(d string) error { return os.WriteFile(filepath.Join(d, "extra"), []byte("x"), 0o600) })
	if !s.Get(k, &got) || got != "yes" {
		t.Errorf("got %q", got)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(k), "extra")); err != nil {
		t.Error("the files beside it were lost")
	}
	if s.Fresh().Get(k, &got) {
		t.Error("a fresh store found an old result")
	}
	s.Fresh().Put(k, "new", nil)
	if s.Get(k, &got); got != "new" {
		t.Errorf("a fresh result did not take the old one's place: %q", got)
	}
	s.Put(s.Key("half"), "no", func(string) error { return errors.New("disk full") })
	if s.Get(s.Key("half"), &got) {
		t.Error("half a result was kept")
	}
	if At(t.TempDir(), "m2").Key("a", 1) == k || s.Key("a", 2) == k || s.Key("a1") == s.Key("a", "1") {
		t.Error("two different things share a key")
	}
	var none *Store
	if none.Put("x", 1, nil); none.Get("x", &got) || none.Key("x") != "" || none.Fresh() != nil {
		t.Error("a store that is not there did something")
	}
}

func TestOldResultsGo(t *testing.T) {
	dir := t.TempDir()
	s := At(dir, "m")
	s.Put(s.Key("x"), 1, nil)
	old := time.Now().Add(-keep - time.Hour)
	os.Chtimes(s.Dir(s.Key("x")), old, old)
	var n int
	if At(dir, "m").Get(s.Key("x"), &n) {
		t.Error("an old result was found")
	}
}

func TestNothingIsKeptWhereItCouldBeTamperedWith(t *testing.T) {
	t.Setenv("SEAWORTHY_HOME", t.TempDir())
	t.Setenv("CI", "")
	if Open() == nil {
		t.Fatal("no store on an ordinary machine")
	}
	t.Setenv("CI", "true")
	if Open() != nil {
		t.Error("kept results in CI, where pull request code could plant one for a later run")
	}
	t.Setenv("CI", "")
	t.Setenv("SEAWORTHY_WATERTIGHT", "/my/own/copy")
	if Open() != nil {
		t.Error("kept results from a tool nobody pinned")
	}
}

func TestSettingsArePartOfTheKey(t *testing.T) {
	t.Setenv("SEAWORTHY_HOME", t.TempDir())
	t.Setenv("CI", "")
	f := filepath.Join(t.TempDir(), "osv.json")
	os.WriteFile(f, []byte("1"), 0o600)
	t.Setenv("SEAWORTHY_OSV_FILE", f)
	a := Open().Key("x")
	if Open().Key("x") != a {
		t.Fatal("the key is not stable")
	}
	os.WriteFile(f, []byte("2"), 0o600) // same setting, different contents
	b := Open().Key("x")
	t.Setenv("NODE_ENV", "production")
	if c := Open().Key("x"); a == b || b == c {
		t.Error("a change of settings kept the same key")
	}
}
