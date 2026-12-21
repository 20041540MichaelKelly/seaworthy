package policy

import (
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func TestParseRejectsMistakes(t *testing.T) {
	for name, in := range map[string]string{
		"typo in a key":      `{"gate":{"clash":{"mode":"block"}}}`,
		"unknown gate":       `{"gates":{"clsh":{"mode":"block"}}}`,
		"unknown mode":       `{"gates":{"clash":{"mode":"blok"}}}`,
		"no versions":        `{"gates":{"shipshape":{"mode":"block"}}}`,
		"criteria unset":     `{"gates":{"criteria":{"mode":"block","projects":["ADS"]}}}`,
		"ticket prefix":      `{"gates":{"criteria":{"mode":"block","run":"x","projects":["ads-"]}}}`,
		"waiver for ever":    `{"waivers":[{"gate":"customs","rule":"CUS401","by":"a","reason":"b"}]}`,
		"waiver by nobody":   `{"waivers":[{"gate":"customs","rule":"CUS401","reason":"b","until":"2027-01-01"}]}`,
		"waiver bad pattern": `{"waivers":[{"gate":"customs","rule":"C","by":"a","reason":"b","until":"2027-01-01","path":"[x"}]}`,
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFloorOnlyTightens(t *testing.T) {
	repo, _ := Parse([]byte(`{"gates":{"customs":{"mode":"off"},"clash":{"mode":"block"},"watertight":{"mode":"warn"}}}`))
	org, _ := Parse([]byte(`{"gates":{"customs":{"mode":"block"},"clash":{"mode":"warn"},"watertight":{"mode":"warn"},"shipshape":{"mode":"warn","current":"1.35","target":"1.36"}},"verify":["make test"]}`))
	raised := repo.Floor(org)
	if repo.Gates["customs"].Mode != "block" || repo.Gates["clash"].Mode != "block" || repo.Gates["watertight"].Mode != "warn" {
		t.Fatalf("wrong modes: %+v", repo.Gates)
	}
	if g := repo.Gates["shipshape"]; g.Mode != "warn" || g.Target != "1.36" {
		t.Fatalf("shipshape not raised with versions: %+v", g)
	}
	if len(raised) != 2 || len(repo.Verify) != 1 {
		t.Fatalf("raised %v, verify %v", raised, repo.Verify)
	}
}

func TestWaiversExpire(t *testing.T) {
	p, err := Parse([]byte(`{"waivers":[{"gate":"customs","rule":"CUS401","path":"ci/*.yml","by":"Mia","reason":"pinned upstream","until":"2026-12-31"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := func(file string) []model.Finding {
		return []model.Finding{{Gate: "customs", Rule: "CUS401", File: file}}
	}
	last, after := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	fs := f("ci/a.yml")
	if p.Waive(fs, last); !strings.Contains(fs[0].Waived, "Mia") {
		t.Error("not waived on its last day")
	}
	if fs = f("ci/a.yml"); true {
		p.Waive(fs, after)
	}
	if fs[0].Waived != "" || len(p.Expired(after)) != 1 {
		t.Error("still waived after it expired")
	}
	if fs = f("src/a.yml"); true {
		p.Waive(fs, last)
	}
	if fs[0].Waived != "" {
		t.Error("waived outside its path")
	}
}
