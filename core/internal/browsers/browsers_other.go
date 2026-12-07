//go:build !windows

package browsers

import (
	"os/exec"

	"strelka/proto"
)

func find() []proto.BrowserInfo {
	candidates := []string{
		"google-chrome",
		"google-chrome-stable",
		"yandex-browser",
		"yandex-browser-stable",
		"microsoft-edge",
		"microsoft-edge-stable",
		"firefox",
		"opera",
		"brave-browser",
		"vivaldi",
		"vivaldi-stable",
		"zen-browser",
		"librewolf",
		"waterfox",
		"floorp",
		"chromium",
		"chromium-browser",
	}
	var out []proto.BrowserInfo
	for _, bin := range candidates {
		path, err := exec.LookPath(bin)
		if err != nil {
			continue
		}
		if info, ok := Classify("", path, false); ok {
			out = append(out, info)
		}
	}
	return out
}
