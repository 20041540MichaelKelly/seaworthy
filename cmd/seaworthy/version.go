// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// release is set when a release is built. Otherwise the commit is shown.
var release string

func versionCmd([]string) (int, error) {
	v := release
	if v == "" {
		v = "development build"
		if b, ok := debug.ReadBuildInfo(); ok {
			for _, s := range b.Settings {
				if s.Key == "vcs.revision" {
					v += " " + s.Value[:min(7, len(s.Value))]
				}
			}
		}
	}
	fmt.Printf("seaworthy %s, %s/%s\n", v, runtime.GOOS, runtime.GOARCH)
	return 0, nil
}
