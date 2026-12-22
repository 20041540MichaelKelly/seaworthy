// SPDX-License-Identifier: MIT

package criteria

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	numRe   = regexp.MustCompile(`(?i)([$€£]\s?)?(\d[\d,]*(?:\.\d+)?)\s*(%|percent\b|ms\b|milliseconds?\b|s\b|secs?\b|seconds?\b|mins?\b|minutes?\b|hours?\b|days?\b|[kmg]b\b)?`)
	wordNum = regexp.MustCompile(`(?i)\b(two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|half|twice)\b(?:[\s-]+(percent|seconds?|minutes?|hours?|days?)\b)?`)
	codeNum = regexp.MustCompile(`(?:^|[^\w.])(\d[\d_]*(?:\.\d+)?)`)
	words   = map[string]float64{"two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12, "half": .5, "twice": 2}
	comment = regexp.MustCompile(`(?m)/\*[\s\S]*?\*/|(?:^|\s)//.*$|^\s*#.*$`)
	// Any quoted text that holds a criterion's number is a test's name.
	titles = []*regexp.Regexp{
		regexp.MustCompile(`"[^"\n]*[A-Za-z][A-Za-z0-9]+-\d+\.\d+[^"\n]*"`),
		regexp.MustCompile(`'[^'\n]*[A-Za-z][A-Za-z0-9]+-\d+\.\d+[^'\n]*'`),
		regexp.MustCompile("`[^`\\n]*[A-Za-z][A-Za-z0-9]+-\\d+\\.\\d+[^`\\n]*`"),
	}
	vagueRe = regexp.MustCompile(`(?i)\b(fast|quick(?:ly)?|slow(?:ly)?|easy|easily|user[- ]friendly|intuitive|properly|correctly|as expected|appropriate(?:ly)?|reasonable|seamless(?:ly)?|robust|gracefully|etc)\b`)
	lettrs  = regexp.MustCompile(`[a-z]{4,}`)
)

// Number is a figure the ticket states, and the ways code may write it.
type Number struct {
	Said string
	Ways []float64
}

// Numbers finds the figures in a criterion.
func Numbers(text string) []Number {
	text = oneID.ReplaceAllString(text, " ")
	var out []Number
	add := func(said, unit string, n float64, money bool) {
		w, u := []float64{n}, strings.ToLower(unit)
		switch {
		case u == "%" || u == "percent":
			w = append(w, n/100, 1+n/100, 1-n/100, 100+n, 100-n)
		case u == "s" || strings.HasPrefix(u, "sec"):
			w = append(w, n*1000)
		case u == "ms" || strings.HasPrefix(u, "milli"):
			w = append(w, n/1000)
		case strings.HasPrefix(u, "min"):
			w = append(w, n*60, n*60000)
		case strings.HasPrefix(u, "hour"):
			w = append(w, n*60, n*3600, n*3600000)
		case strings.HasPrefix(u, "day"):
			w = append(w, n*24, n*1440, n*86400, n*86400000)
		case u == "kb" || u == "mb" || u == "gb":
			p := map[string]float64{"kb": 1, "mb": 2, "gb": 3}[u]
			w = append(w, n*math.Pow(1024, p), n*math.Pow(1000, p))
		}
		if money {
			w = append(w, n*100)
		}
		out = append(out, Number{strings.TrimSpace(said), w})
	}
	for _, m := range numRe.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > 0 && alnum(text[m[0]-1]) || m[1] < len(text) && m[6] < 0 && alnum(text[m[1]]) {
			continue // part of a word, such as H264 or 4K
		}
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		if n, err := strconv.ParseFloat(strings.ReplaceAll(g(2), ",", ""), 64); err == nil {
			add(g(0), g(3), n, g(1) != "")
		}
	}
	for _, m := range wordNum.FindAllStringSubmatch(text, -1) {
		add(m[0], m[2], words[strings.ToLower(m[1])], false)
	}
	return out
}

// Absent returns the figures that appear nowhere in the given code. Test names
// and comments do not count: copying the ticket's words proves nothing.
func Absent(text, code string) []string {
	for _, r := range titles {
		code = r.ReplaceAllString(code, " ")
	}
	code = comment.ReplaceAllString(code, " ")
	have := map[float64]bool{}
	for _, m := range codeNum.FindAllStringSubmatch(code, -1) {
		if v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], "_", ""), 64); err == nil {
			have[round(v)] = true
		}
	}
	var out []string
	for _, n := range Numbers(text) {
		ok := false
		for _, w := range n.Ways {
			ok = ok || have[round(w)]
		}
		if !ok {
			out = append(out, n.Said)
		}
	}
	return out
}

func round(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// Vague returns a word that makes a criterion impossible to test as written,
// unless the criterion also gives a figure.
func Vague(text string) string {
	if len(Numbers(text)) > 0 {
		return ""
	}
	return vagueRe.FindString(text)
}

// SameTopic reports whether a test name shares any word of substance with its
// criterion. It catches a tag stuck on an unrelated test, or a renumbered ticket.
func SameTopic(text string, names []string) bool {
	want := map[string]bool{}
	for _, w := range lettrs.FindAllString(strings.ToLower(text), -1) {
		want[w[:4]] = true
	}
	if len(want) == 0 {
		return true
	}
	for _, n := range names {
		for _, w := range lettrs.FindAllString(strings.ToLower(Plain(n)), -1) {
			if want[w[:4]] {
				return true
			}
		}
	}
	return false
}
