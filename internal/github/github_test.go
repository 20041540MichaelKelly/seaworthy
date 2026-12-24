// SPDX-License-Identifier: MIT

package github

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func serve(t *testing.T, h func(method, path, body string) (int, any)) *Client {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Error("no token sent")
		}
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 && r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s does not say it is sending JSON", r.Method, r.URL)
		}
		code, v := h(r.Method, strings.TrimPrefix(r.URL.String(), "/repos/o/r"), string(b))
		w.WriteHeader(code)
		if raw, ok := v.([]byte); ok {
			w.Write(raw)
		} else {
			json.NewEncoder(w).Encode(v)
		}
	}))
	t.Cleanup(s.Close)
	return &Client{API: s.URL, Token: "tok", Repo: "o/r", HTTP: s.Client()}
}

func TestOpenSkipsDraftsAndForks(t *testing.T) {
	pr := func(n int, repo string, draft bool) map[string]any {
		return map[string]any{"number": n, "title": "T", "draft": draft, "user": map[string]string{"login": "u"},
			"head": map[string]any{"ref": fmt.Sprint("b", n), "sha": fmt.Sprint("s", n), "repo": map[string]string{"full_name": repo}}}
	}
	c := serve(t, func(m, p, b string) (int, any) {
		return 200, []any{pr(1, "O/R", false), pr(2, "o/r", true), pr(3, "someone/r", false)}
	})
	prs, forks, err := c.Open("main")
	if err != nil || len(prs) != 1 || prs[0].Name != "b1" || forks != 1 {
		t.Fatalf("%+v %d %v", prs, forks, err)
	}
}

func TestFetchTakesTheNewestResult(t *testing.T) {
	pack := func(s string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		f, _ := z.Create("report.json")
		io.WriteString(f, s)
		z.Close()
		return b.Bytes()
	}
	var c *Client
	c = serve(t, func(m, p, b string) (int, any) {
		if strings.HasPrefix(p, "/zip/") {
			return 200, pack(p)
		}
		return 200, map[string]any{"artifacts": []map[string]any{
			{"archive_download_url": c.API + "/repos/o/r/zip/old", "created_at": "2026-01-01T00:00:00Z"},
			{"archive_download_url": c.API + "/repos/o/r/zip/new", "created_at": "2026-01-02T00:00:00Z"},
			{"archive_download_url": c.API + "/repos/o/r/zip/gone", "created_at": "2026-01-03T00:00:00Z", "expired": true}}}
	})
	dir := t.TempDir()
	n, err := c.Fetch([]model.PR{{Head: "abc"}}, dir)
	b, _ := os.ReadFile(filepath.Join(dir, "abc.json"))
	if err != nil || n != 1 || string(b) != "/zip/new" {
		t.Fatalf("%d %v %s", n, err, b)
	}
}

func TestPost(t *testing.T) {
	p := &model.Plan{Base: "main", BaseSHA: "0000000", PRs: []model.PR{
		{Name: "a", Number: 1, Head: "s1aaaaa", Verdict: model.Pass}, {Name: "b", Number: 2, Head: "s2aaaaa", Verdict: model.Pass},
		{Name: "c", Number: 3, Head: "s3aaaaa", Verdict: model.Blocked}, {Name: "d", Number: 4, Head: "moved00", Verdict: model.Pass}},
		Slots: []model.Slot{{Name: "a", Place: model.Merge, Order: 1}, {Name: "b", Place: model.Hold, WaitFor: "a", Reason: "x"},
			{Name: "c", Place: model.Fix, Reason: strings.Repeat("é", 300)}, {Name: "d", Place: model.Merge, Order: 2}}}
	var log []string
	c := serve(t, func(m, path, body string) (int, any) {
		var n int
		if k, _ := fmt.Sscanf(path, "/pulls/%d", &n); k == 1 {
			return 200, map[string]any{"head": map[string]string{"sha": fmt.Sprintf("s%daaaaa", n)}}
		}
		if m == "GET" { // the user's own copy of the marker must not be edited
			if strings.HasPrefix(path, "/issues/2/") {
				return 200, []any{map[string]any{"id": 8, "body": marker, "user": map[string]string{"type": "User"}}, map[string]any{"id": 9, "body": marker + " old", "user": map[string]string{"type": "Bot"}}}
			}
			return 200, []any{}
		}
		var s struct{ State, Description string }
		json.Unmarshal([]byte(body), &s)
		if len([]rune(s.Description)) > 140 {
			t.Error("description too long for GitHub")
		}
		log = append(log, strings.TrimSpace(m+" "+path+" "+s.State))
		return 201, map[string]any{}
	})
	if err := c.Post(p, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	want := "POST /statuses/s1aaaaa success\nPOST /issues/1/comments\nPOST /statuses/s2aaaaa pending\nPATCH /issues/comments/9\nPOST /statuses/s3aaaaa failure\nPOST /issues/3/comments"
	if got := strings.Join(log, "\n"); got != want {
		t.Errorf("got:\n%s", got)
	}
}
