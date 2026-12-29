// SPDX-License-Identifier: MIT

package gitx

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func commit(t *testing.T, r Repo, files map[string]string) string {
	t.Helper()
	for p, s := range files {
		f := filepath.Join(r.Dir, p)
		if s == "" {
			if err := os.Remove(f); err != nil {
				t.Fatal(err)
			}
			continue
		}
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if _, err := r.Git(a...); err != nil {
			t.Fatal(err)
		}
	}
	s, err := r.SHA("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTreeAndDiff(t *testing.T) {
	r := Repo{t.TempDir()}
	if _, err := r.Git("init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a line that stays the same\n", 20)
	a := commit(t, r, map[string]string{"one.txt": "1\n2\n3\n", "gone.txt": "x\n", "dir/was here.txt": long, "blob.bin": "a\x00b", "empty.txt": "\n"})
	b := commit(t, r, map[string]string{"one.txt": "1\n++ b/two\n3\n4", "gone.txt": "", "dir/was here.txt": "", "dir/is here.txt": long + "one more\n", "new.txt": "-- a\r\n"})
	got, err := r.Diff(a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{Path: "dir/is here.txt", Old: "dir/was here.txt", Added: []Line{{21, "one more"}}},
		{Path: "gone.txt", Old: "gone.txt", Gone: true, Removed: []Line{{1, "x"}}},
		{Path: "new.txt", Added: []Line{{1, "-- a"}}},
		{Path: "one.txt", Old: "one.txt", Added: []Line{{2, "++ b/two"}, {4, "4"}}, Removed: []Line{{2, "2"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	rd, err := r.Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	ta, err := rd.Tree(a)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := rd.Tree(b)
	if err != nil {
		t.Fatal(err)
	}
	if ta.Read("one.txt") != "1\n2\n3\n" || tb.Read("one.txt") != "1\n++ b/two\n3\n4" || ta.Read("blob.bin") != "" || ta.Read("no.txt") != "" || !ta.Has("gone.txt") || tb.Has("gone.txt") {
		t.Error("files are read wrong")
	}
	m := ta.With(tb, []string{"one.txt", "gone.txt", "new.txt"})
	if m.Read("one.txt") != "1\n++ b/two\n3\n4" || m.Has("gone.txt") || m.Read("new.txt") != "-- a\n" || !m.Has("dir/was here.txt") || !ta.Has("gone.txt") {
		t.Error("one tree over another is wrong")
	}
	if p := tb.Paths(); len(p) != 5 || p[0] != "blob.bin" {
		t.Errorf("paths: %v", p)
	}
	if _, err := r.Diff(a, "nosuch"); err == nil {
		t.Error("a commit that is not there went unnoticed")
	}
}
