// SPDX-License-Identifier: MIT

package criteria

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Case is one test's result.
type Case struct {
	Name  string
	State string // pass, fail or skip
	Why   string // for a failure, what the runner said, in a line
}

// Parse reads JUnit XML, which nearly every test runner can write, or the
// output of go test -json. Text around the report is ignored.
func Parse(b []byte) ([]Case, error) {
	if i := bytes.Index(b, []byte("<testsuite")); i >= 0 {
		return junit(b[i:])
	}
	if bytes.Contains(b, []byte(`"Action":`)) {
		return gotest(b)
	}
	return nil, errors.New("no JUnit XML or go test -json output found")
}

func junit(b []byte) ([]Case, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var out []Case
	var suites []string
	var cur *Case
	depth := 0
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch e := t.(type) {
		case xml.StartElement:
			depth++
			attr := func(n string) string {
				for _, a := range e.Attr {
					if a.Name.Local == n {
						return a.Value
					}
				}
				return ""
			}
			switch e.Name.Local {
			case "testsuite":
				suites = append(suites, attr("name"))
			case "testcase":
				cur = &Case{State: "pass", Name: strings.TrimSpace(strings.Join(append(append([]string(nil), suites...), attr("classname"), attr("name")), " "))}
			case "failure", "error":
				if cur != nil {
					cur.State = "fail"
					if cur.Why = gist(attr("message")); cur.Why == "" {
						if t, err := d.Token(); err == nil { // the text inside
							if x, ok := t.(xml.CharData); ok {
								cur.Why = gist(string(x))
							} else if _, ok := t.(xml.EndElement); ok {
								depth--
							}
						}
					}
				}
			case "skipped":
				if cur != nil && cur.State == "pass" {
					cur.State = "skip"
				}
			}
		case xml.EndElement:
			depth--
			switch e.Name.Local {
			case "testsuite":
				if len(suites) > 0 {
					suites = suites[:len(suites)-1]
				}
			case "testcase":
				if cur != nil {
					out, cur = append(out, *cur), nil
				}
			}
			if depth == 0 {
				return out, nil // anything after the report is not ours
			}
		}
	}
	return nil, errors.New("the test report is cut short")
}

// gist squeezes a failure message into one short line.
func gist(s string) string {
	s = strings.TrimSpace(s)
	for _, p := range []string{"Expected values to be strictly equal:", "Expected values to be strictly deep-equal:"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:159]) + "…"
	}
	return s
}

func gotest(b []byte) ([]Case, error) {
	var out []Case
	said := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		var e struct{ Action, Test, Output string }
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Test == "" {
			continue
		}
		if o := strings.TrimSpace(e.Output); e.Action == "output" && o != "" && !strings.HasPrefix(o, "---") && !strings.HasPrefix(o, "===") {
			said[e.Test] = o
		}
		if e.Action == "pass" || e.Action == "fail" || e.Action == "skip" {
			c := Case{Name: e.Test, State: e.Action}
			if e.Action == "fail" {
				c.Why = gist(said[e.Test])
			}
			out = append(out, c)
		}
	}
	return out, sc.Err()
}

// Outcome gathers every test tagged with one criterion.
type Outcome struct {
	Pass, Fail, Skip int
	Names            []string
	Why              string // what the first failure said
}

// OK means there is a test, and nothing tagged with this criterion failed.
func (o Outcome) OK() bool { return o.Pass > 0 && o.Fail == 0 }

// Any reports whether a test exists at all.
func (o Outcome) Any() bool { return o.Pass+o.Fail+o.Skip > 0 }

// ByCriterion sorts results by the criteria the tests are tagged with.
func ByCriterion(cs []Case, projects []string) map[string]Outcome {
	out := map[string]Outcome{}
	for _, c := range cs {
		for _, id := range IDs(c.Name, projects) {
			o := out[id]
			switch c.State {
			case "pass":
				o.Pass++
			case "fail":
				o.Fail++
				if o.Why == "" {
					o.Why = c.Why
				}
			default:
				o.Skip++
			}
			o.Names = append(o.Names, c.Name)
			out[id] = o
		}
	}
	return out
}
