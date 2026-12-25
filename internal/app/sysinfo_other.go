//go:build !windows && !darwin

package app

import (
	"os"
	"runtime"
	"strings"
)

// osVersion is the distribution's name from os-release, as Linux reports
// it.
func osVersion() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}

// gpuNames is empty here: GStreamer picks the decoder, and its own log
// says which.
func gpuNames() []string { return nil }

func gpuIDs() []string { return nil }

func processResources() string { return goAndPlayerResources() }

func displayDiagnostics() []string { return nil }
