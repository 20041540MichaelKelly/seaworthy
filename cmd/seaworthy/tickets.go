// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
)

var ticketKey = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)

// ticketsCmd reads tickets and prints what will have to be shown for each, so
// it is useful before any code is written. It never writes to Jira.
func ticketsCmd(args []string) (int, error) {
	fs := flags("tickets")
	out := fs.String("out", "", "also write the tickets to this file, for --tickets")
	file := fs.String("file", "", "read tickets from this file instead of Jira")
	text := fs.String("find-in", "", "find the ticket keys in this text, such as a branch name and title")
	field := fs.String("field", os.Getenv("JIRA_CRITERIA_FIELD"), "Jira field holding the criteria, such as customfield_10042")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	var f criteria.File
	if *file != "" {
		b, err := criteria.Load(*file)
		if err != nil {
			return 2, err
		}
		show(b)
		return 0, nil
	}
	keys := append(fs.Args(), ticketKey.FindAllString(*text, -1)...)
	f.Tickets = []criteria.FileTicket{}
	if len(keys) == 0 && *text == "" {
		return 2, errors.New("name at least one ticket, for example: seaworthy tickets ADS-41")
	}
	if len(keys) > 0 {
		j, err := criteria.FromEnv()
		if err != nil {
			return 2, err
		}
		j.Field = *field
		seen := map[string]bool{}
		for _, k := range keys {
			if seen[k] {
				continue
			}
			seen[k] = true
			t, err := j.Get(k)
			if err != nil {
				return 2, err
			}
			if t == nil {
				fmt.Printf("%s: no such ticket, or this account cannot see it\n", k)
				continue
			}
			f.Tickets = append(f.Tickets, *t)
		}
	}
	b, err := f.Book()
	if err != nil {
		return 2, err
	}
	show(b)
	if *out != "" {
		return 0, writeJSON(*out, f)
	}
	return 0, nil
}

func show(b criteria.Book) {
	for _, k := range b.Keys() {
		t := b[k]
		fmt.Printf("\n%s  %s\n", t.Key, t.Title)
		if len(t.Criteria) == 0 {
			fmt.Println("  No acceptance criteria found. Add an \"Acceptance criteria\" list to the ticket.")
		}
		for _, c := range t.Criteria {
			fmt.Printf("  [%s] %s\n", c.ID, c.Text)
			if v := criteria.Vague(c.Text); v != "" {
				fmt.Printf("      no test can settle \"%s\"; ask for a figure or an example\n", v)
			}
		}
	}
	fmt.Println("\nGive each one a test with its number in the name, for example \"[ADS-41.1] live sport costs 25% more\".")
}
