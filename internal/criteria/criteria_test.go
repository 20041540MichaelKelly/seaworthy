// SPDX-License-Identifier: MIT

package criteria

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

var ads = []string{"ADS"}

func TestMentions(t *testing.T) {
	n := Mentions("ana/ADS-41-price\nLive sport (ads-41.1), see UTF-8, ROADS-41 and ADS-9x\nADS-60", ads)
	if !reflect.DeepEqual(n.Keys, []string{"ADS-41", "ADS-60"}) || !reflect.DeepEqual(n.Only["ADS-41"], []string{"ADS-41.1"}) {
		t.Errorf("%+v", n)
	}
	for name, want := range map[string]string{"[ADS-41.1] x": "ADS-41.1", "test_ads_41_2_price": "ADS-41.2", "TestADS_41_10": "ADS-41.10",
		"TestX/[ADS-41.3]_y": "ADS-41.3", "ADS-41 AC1": "", "roads_41_1": "", "[ADS-41.1][ADS-41.2] both": "ADS-41.1 ADS-41.2"} {
		if got := strings.Join(IDs(name, ads), " "); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestBook(t *testing.T) {
	b, err := File{[]FileTicket{{Key: "ADS-1", Criteria: []string{"AC2: second", "1. first (replaces ADS-9.1 and ads-9.2)"}}}}.Book()
	if err != nil {
		t.Fatal(err)
	}
	c := b["ADS-1"].Criteria
	if c[0].ID != "ADS-1.2" || c[0].Text != "second" || c[1].ID != "ADS-1.1" || !reflect.DeepEqual(c[1].Replaces, []string{"ADS-9.1", "ADS-9.2"}) {
		t.Errorf("%+v", c)
	}
	if _, err := (File{[]FileTicket{{Key: "ADS-1", Criteria: []string{"plain", "1. also one"}}}}).Book(); err == nil {
		t.Error("two criteria with one number")
	}
	if b, _ := (File{[]FileTicket{{Key: "ADS-1", Criteria: []string{"20 seconds at most"}}}}).Book(); b["ADS-1"].Criteria[0].ID != "ADS-1.1" {
		t.Error("a figure was read as a number")
	}
}

func TestParse(t *testing.T) {
	for name, in := range map[string]string{
		"nested junit": `> npm test
<?xml version="1.0"?><testsuites><testsuite name="[ADS-1.1] price"><testcase name="a"/><testcase name="b"><failure>x</failure></testcase></testsuite><testsuite name="s"><testcase name="[ADS-1.2] c" classname="k"><skipped/></testcase></testsuite></testsuites> trailing`,
		"go": `{"Action":"run","Test":"TestADS_1_1"}
{"Action":"pass","Test":"TestADS_1_1/a"}
not json
{"Action":"fail","Test":"TestADS_1_1"}
{"Action":"skip","Test":"TestADS_1_2"}
{"Action":"fail","Package":"p"}`,
	} {
		cs, err := Parse([]byte(in))
		if err != nil {
			t.Fatal(name, err)
		}
		o := ByCriterion(cs, ads)
		if x := o["ADS-1.1"]; x.Pass != 1 || x.Fail != 1 || x.OK() {
			t.Errorf("%s: %+v", name, o)
		}
		if x := o["ADS-1.2"]; x.OK() || !x.Any() {
			t.Errorf("%s: a skipped test counted: %+v", name, o)
		}
	}
	for _, bad := range []string{"", "all good!", `<testsuites><testcase name="a"/>`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFigures(t *testing.T) {
	for _, c := range []struct{ text, code, miss string }{
		{"dropped after 800 ms", "const T = 8000", "800 ms"},
		{"dropped after 800 ms", "const T = 800", ""},
		{"dropped after 800 ms", "const T = 0.8", ""},
		{"costs 25% more", "price *= 1.25", ""},
		{"costs 25% more", "price *= 1.52", "25%"},
		{"after two minutes", "LIMIT = 120", ""},
		{"at most 10,000 rows", "limit = 10_000", ""},
		{"costs $20", "cents = 2000", ""},
		{"replaces ADS-12.1", "", ""},
		{"plays H264 in 4K", "", ""},
		{"no figure at all", "", ""},
		{"three times a day", "CAP = 4", "three"},
		{"dropped after 800 ms", "// 800 ms\nconst T = 8000", "800 ms"},
		{"dropped after 800 ms", "test(\"[ADS-1.1] a show's ad is dropped after 800 ms\", 8000)", "800 ms"},
		{"dropped after 800 ms", "test('[ADS-1.1] dropped', () => assert.equal(wait, 800))", ""},
		{"dropped after 800 ms", "test('[ADS-1.1] dropped after 800 ms', 8000)", "800 ms"},
	} {
		if got := strings.Join(Absent(c.text, c.code), ","); got != c.miss {
			t.Errorf("%q in %q: missing %q, want %q", c.text, c.code, got, c.miss)
		}
	}
	if Vague("Pages load quickly") == "" || Vague("Pages load quickly, in 2 seconds") != "" || Vague("Captions stay on") != "" {
		t.Error("vague")
	}
	if SameTopic("Captions stay on screen", []string{"[ADS-1.1] adds two prices"}) || !SameTopic("Captions stay on screen", []string{"test_ads_1_1_caption_visible"}) {
		t.Error("topic")
	}
}

func TestPlaintextCriteria(t *testing.T) {
	for name, in := range map[string]string{
		"wiki":     "Why\n* not this\nh3. Acceptance Criteria\n* one\n# two\nh3. Notes\n* nor this",
		"markdown": "## Acceptance criteria\n- [ ] one\n- [x] two\n\n## Notes\n- no",
		"label":    "*Acceptance criteria:*\none\ntwo",
	} {
		if got := strings.Join(Section(Plaintext(in)), "|"); got != "one|two" {
			t.Errorf("%s: %q", name, got)
		}
	}
	g := Section(Plaintext("Acceptance criteria\nGiven a\nWhen b\nThen c\nAnd d\n\nGiven e\nThen f\nScenario: g\nGiven h\nThen i"))
	if len(g) != 3 || g[0] != "Given a, When b, Then c, And d" || !strings.HasPrefix(g[2], "Scenario: g, Given h") {
		t.Errorf("%q", g)
	}
	if got := Section(Plaintext("no list here\n* a")); len(got) != 0 {
		t.Errorf("made up criteria: %q", got)
	}
}

func TestJira(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("wrote to Jira")
		}
		u, p, basic := r.BasicAuth()
		switch {
		case strings.HasSuffix(r.URL.Path, "/ADS-404"):
			w.WriteHeader(404)
		case strings.HasSuffix(r.URL.Path, "/ADS-403"):
			w.WriteHeader(403)
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/ADS-41") && basic && u == "me@example.com" && p == "tok":
			w.Write([]byte(`{"key":"ADS-41","fields":{"summary":"Live sport","description":{"type":"doc","version":1,"content":[
 {"type":"paragraph","content":[{"type":"text","text":"Why we want it"}]},
 {"type":"panel","content":[{"type":"heading","attrs":{"level":3},"content":[{"type":"text","text":"Acceptance Criteria"}]},
 {"type":"orderedList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Live sport costs "},{"type":"text","text":"25%","marks":[{"type":"strong"}]},{"type":"text","text":" more"}]}]},
 {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"The invoice shows it"}]}]}]}]}]},
 "customfield_1":{"type":"doc","content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"From the field"}]}]}]}]}}}`))
		case strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/ADS-41") && r.Header.Get("Authorization") == "Bearer tok":
			w.Write([]byte(`{"fields":{"summary":"S","description":"h2. Acceptance criteria\r\n* one"}}`))
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(500)
		}
	}))
	defer s.Close()
	j := &Jira{Base: s.URL, Email: "me@example.com", Token: "tok", HTTP: s.Client()}
	k, err := j.Get("ADS-41")
	if err != nil || k.Title != "Live sport" || !reflect.DeepEqual(k.Criteria, []string{"Live sport costs 25% more", "The invoice shows it"}) {
		t.Errorf("cloud: %+v %v", k, err)
	}
	j.Field = "customfield_1"
	if k, _ := j.Get("ADS-41"); !reflect.DeepEqual(k.Criteria, []string{"From the field"}) {
		t.Errorf("field: %+v", k)
	}
	j.Field, j.Email = "", ""
	if k, err := j.Get("ADS-41"); err != nil || !reflect.DeepEqual(k.Criteria, []string{"one"}) {
		t.Errorf("data center: %+v %v", k, err)
	}
	if k, err := j.Get("ADS-404"); k != nil || err != nil {
		t.Error("a missing ticket should be nil")
	}
	if _, err := j.Get("ADS-403"); err == nil {
		t.Error("a refusal went unnoticed")
	}
	if _, err := j.Get("../x"); err == nil {
		t.Error("a key can change the address")
	}
}
