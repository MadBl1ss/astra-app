//go:build !windows

package subs

import (
	"os"
	"strings"
)

// deviceOSVer returns the OS version sent in x-ver-os on Linux and other Unixes.
func deviceOSVer() string {
	raw, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(ln), "VERSION_ID="); ok {
				if v = strings.Trim(v, `"'`); v != "" {
					return v
				}
			}
		}
	}
	return "unknown"
}
