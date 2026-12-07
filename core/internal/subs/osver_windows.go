//go:build windows

package subs

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// deviceOSVer returns the Windows version sent in x-ver-os (e.g. "10.0.22631").
// Remnawave panels with strict HWID checks expect this alongside x-device-os.
func deviceOSVer() string {
	v := windows.RtlGetVersion()
	if v == nil || v.MajorVersion == 0 {
		return "10"
	}
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
