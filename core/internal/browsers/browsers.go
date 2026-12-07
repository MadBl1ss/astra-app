// Package browsers finds web browsers installed on the machine so the Rules
// screen and first-run wizard can offer simple tiles for routing a whole
// browser through the VPN in Smart mode.
package browsers

import (
	"sort"
	"strings"

	"strelka/proto"
)

// Find lists installed web browsers, deduplicated by process name and sorted
// in a predictable order.
func Find() []proto.BrowserInfo {
	return DedupeAndSort(find())
}

// ParseCommandPath extracts the executable path from a Windows registry shell
// command such as `"C:\Program Files\Google\Chrome\Application\chrome.exe" -- "%1"`.
func ParseCommandPath(cmd string) string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return ""
	}
	if s[0] == '"' {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			return strings.TrimSpace(s[1 : 1+end])
		}
		return strings.TrimSpace(s[1:])
	}
	lower := strings.ToLower(s)
	if idx := strings.Index(lower, ".exe"); idx >= 0 {
		return strings.TrimSpace(s[:idx+4])
	}
	if sp := strings.IndexAny(s, " \t"); sp >= 0 {
		return s[:sp]
	}
	return s
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Classify turns a discovered executable (and optional registry display name)
// into a BrowserInfo. Non-browsers like Internet Explorer return ok=false.
// allowUnknown controls whether unrecognized executables (e.g. from Windows'
// StartMenuInternet registry) are returned with id="generic".
func Classify(displayName, exePath string, allowUnknown bool) (proto.BrowserInfo, bool) {
	exePath = strings.TrimSpace(exePath)
	if exePath == "" {
		return proto.BrowserInfo{}, false
	}
	proc := baseName(exePath)
	lowProc := strings.ToLower(proc)
	lowPath := strings.ToLower(exePath)
	lowName := strings.ToLower(strings.TrimSpace(displayName))
	hint := lowPath + " " + lowName

	switch lowProc {
	case "iexplore.exe", "mshta.exe", "rundll32.exe", "cmd.exe", "powershell.exe", "pwsh.exe", "explorer.exe":
		return proto.BrowserInfo{}, false
	case "chrome.exe", "google-chrome", "google-chrome-stable":
		if strings.Contains(hint, "chromium") {
			return proto.BrowserInfo{ID: "chromium", Name: "Chromium", Process: proc, Path: exePath}, true
		}
		return proto.BrowserInfo{ID: "chrome", Name: "Google Chrome", Process: proc, Path: exePath}, true
	case "chromium", "chromium-browser":
		return proto.BrowserInfo{ID: "chromium", Name: "Chromium", Process: proc, Path: exePath}, true
	case "browser.exe":
		if strings.Contains(hint, "yandex") || strings.Contains(hint, "яндекс") {
			return proto.BrowserInfo{ID: "yandex", Name: "Яндекс Браузер", Process: proc, Path: exePath}, true
		}
		return proto.BrowserInfo{}, false
	case "yandex-browser", "yandex-browser-stable":
		return proto.BrowserInfo{ID: "yandex", Name: "Яндекс Браузер", Process: proc, Path: exePath}, true
	case "msedge.exe", "microsoft-edge", "microsoft-edge-stable":
		return proto.BrowserInfo{ID: "edge", Name: "Microsoft Edge", Process: proc, Path: exePath}, true
	case "firefox.exe", "firefox":
		if strings.Contains(hint, "tor browser") || strings.Contains(lowPath, `\tor browser\`) || strings.Contains(lowPath, "/tor-browser/") {
			return proto.BrowserInfo{ID: "tor", Name: "Tor Browser", Process: proc, Path: exePath}, true
		}
		return proto.BrowserInfo{ID: "firefox", Name: "Firefox", Process: proc, Path: exePath}, true
	case "opera.exe", "opera":
		if strings.Contains(hint, "opera gx") {
			return proto.BrowserInfo{ID: "operagx", Name: "Opera GX", Process: proc, Path: exePath}, true
		}
		return proto.BrowserInfo{ID: "opera", Name: "Opera", Process: proc, Path: exePath}, true
	case "brave.exe", "brave-browser":
		return proto.BrowserInfo{ID: "brave", Name: "Brave", Process: proc, Path: exePath}, true
	case "vivaldi.exe", "vivaldi", "vivaldi-stable":
		return proto.BrowserInfo{ID: "vivaldi", Name: "Vivaldi", Process: proc, Path: exePath}, true
	case "zen.exe", "zen-browser":
		return proto.BrowserInfo{ID: "zen", Name: "Zen", Process: proc, Path: exePath}, true
	case "arc.exe":
		return proto.BrowserInfo{ID: "arc", Name: "Arc", Process: proc, Path: exePath}, true
	case "comet.exe":
		return proto.BrowserInfo{ID: "comet", Name: "Comet", Process: proc, Path: exePath}, true
	case "librewolf.exe", "librewolf":
		return proto.BrowserInfo{ID: "librewolf", Name: "LibreWolf", Process: proc, Path: exePath}, true
	case "waterfox.exe", "waterfox":
		return proto.BrowserInfo{ID: "waterfox", Name: "Waterfox", Process: proc, Path: exePath}, true
	case "floorp.exe", "floorp":
		return proto.BrowserInfo{ID: "floorp", Name: "Floorp", Process: proc, Path: exePath}, true
	case "thorium.exe", "thorium-browser":
		return proto.BrowserInfo{ID: "thorium", Name: "Thorium", Process: proc, Path: exePath}, true
	case "atom.exe":
		if strings.Contains(hint, "atom") || strings.Contains(hint, "mail.ru") || strings.Contains(hint, "vk") {
			return proto.BrowserInfo{ID: "atom", Name: "Atom", Process: proc, Path: exePath}, true
		}
		return proto.BrowserInfo{}, false
	}

	if !allowUnknown {
		return proto.BrowserInfo{}, false
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = strings.TrimSuffix(proc, ".exe")
	}
	return proto.BrowserInfo{ID: "generic", Name: name, Process: proc, Path: exePath}, true
}

var rank = map[string]int{
	"chrome":    1,
	"yandex":    2,
	"edge":      3,
	"firefox":   4,
	"operagx":   5,
	"opera":     6,
	"brave":     7,
	"vivaldi":   8,
	"zen":       9,
	"arc":       10,
	"comet":     11,
	"librewolf": 12,
	"waterfox":  13,
	"floorp":    14,
	"thorium":   15,
	"chromium":  16,
	"tor":       17,
	"atom":      18,
	"generic":   99,
}

func rankOf(id string) int {
	if r, ok := rank[id]; ok {
		return r
	}
	return 99
}

// DedupeAndSort merges entries that share a process name (sing-box routes by
// process_name, so two installs of the same .exe toggle the same rule) and
// sorts popular browsers first.
func DedupeAndSort(list []proto.BrowserInfo) []proto.BrowserInfo {
	byProc := make(map[string]proto.BrowserInfo, len(list))
	for _, b := range list {
		key := strings.ToLower(b.Process)
		if key == "" {
			continue
		}
		prev, exists := byProc[key]
		if !exists || rankOf(b.ID) < rankOf(prev.ID) {
			byProc[key] = b
		}
	}
	out := make([]proto.BrowserInfo, 0, len(byProc))
	for _, b := range byProc {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rankOf(out[i].ID), rankOf(out[j].ID)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
