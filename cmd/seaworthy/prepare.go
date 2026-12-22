// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/20041540MichaelKelly/seaworthy/internal/checks"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// prepareCmd readies the checkout it is run in, for a trial: the same packages
// and the same prepare steps that every other check uses. Not for people.
func prepareCmd(args []string) (int, error) {
	if len(args) != 1 {
		return 2, errors.New("this is used by trials, and is not meant to be run by hand")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return 2, err
	}
	var x checks.Borrow
	if err := json.Unmarshal(b, &x); err != nil {
		return 2, err
	}
	dir, err := os.Getwd()
	if err != nil {
		return 2, err
	}
	if err := checks.Prepare(dir, x.Modules, &policy.Policy{Prepare: x.Prepare, Minutes: x.Minutes, Auto: x.Auto}); err != nil {
		return 2, err
	}
	return 0, nil
}
