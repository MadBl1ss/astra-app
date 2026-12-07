//go:build windows

package browsers

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"strelka/internal/procs"
	"strelka/proto"
)

func find() []proto.BrowserInfo {
	var out []proto.BrowserInfo

	// 1. Registered browsers in machine-wide and all loaded user hives.
	// strelkad runs as LocalSystem (Session 0), so scanning HKEY_USERS\<SID>
	// finds per-user installs like Yandex Browser, Opera GX and Vivaldi too.
	scanStartMenu(registry.LOCAL_MACHINE, `SOFTWARE\Clients\StartMenuInternet`, &out)
	scanStartMenu(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Clients\StartMenuInternet`, &out)
	scanStartMenu(registry.CURRENT_USER, `SOFTWARE\Clients\StartMenuInternet`, &out)
	for _, sid := range userSIDs() {
		scanStartMenu(registry.USERS, sid+`\SOFTWARE\Clients\StartMenuInternet`, &out)
	}

	// 2. Well-known install locations (machine + every user profile), for
	// browsers that do not register under StartMenuInternet (e.g. Store/MSIX
	// or portable-style user installs).
	scanKnownPaths(&out)

	// 3. Running user processes, in case a browser is installed in a custom
	// folder (or WindowsApps package directory like Arc).
	if running, err := procs.List(); err == nil {
		for _, p := range running {
			if info, ok := Classify("", p.Path, false); ok {
				out = append(out, info)
			}
		}
	}

	return out
}

func scanStartMenu(root registry.Key, subPath string, out *[]proto.BrowserInfo) {
	k, err := registry.OpenKey(root, subPath, registry.READ)
	if err != nil {
		return
	}
	defer k.Close()

	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return
	}
	for _, sub := range names {
		sk, err := registry.OpenKey(k, sub, registry.READ)
		if err != nil {
			continue
		}
		display, _, _ := sk.GetStringValue("")
		if ck, err := registry.OpenKey(sk, `Capabilities`, registry.READ); err == nil {
			if appName, _, err := ck.GetStringValue("ApplicationName"); err == nil && appName != "" {
				display = appName
			}
			ck.Close()
		}
		var cmd string
		if cmdKey, err := registry.OpenKey(sk, `shell\open\command`, registry.READ); err == nil {
			cmd, _, _ = cmdKey.GetStringValue("")
			cmdKey.Close()
		}
		sk.Close()

		exe := ParseCommandPath(cmd)
		if !fileExists(exe) {
			continue
		}
		if info, ok := Classify(display, exe, true); ok {
			*out = append(*out, info)
		}
	}
}

func userSIDs() []string {
	names, err := registry.USERS.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range names {
		if !strings.HasPrefix(s, "S-1-5-21-") || strings.HasSuffix(strings.ToLower(s), "_classes") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func userProfiles() []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		low := strings.ToLower(p)
		if seen[low] {
			return
		}
		seen[low] = true
		dirs = append(dirs, p)
	}

	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`, registry.READ); err == nil {
		if sids, err := k.ReadSubKeyNames(-1); err == nil {
			for _, sid := range sids {
				if !strings.HasPrefix(sid, "S-1-5-21-") {
					continue
				}
				if sk, err := registry.OpenKey(k, sid, registry.READ); err == nil {
					if p, _, err := sk.GetStringValue("ProfileImagePath"); err == nil {
						add(os.ExpandEnv(p))
					}
					sk.Close()
				}
			}
		}
		k.Close()
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	return dirs
}

func scanKnownPaths(out *[]proto.BrowserInfo) {
	progDirs := []string{
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramFiles(x86)"),
	}
	machineRel := []string{
		`Google\Chrome\Application\chrome.exe`,
		`Microsoft\Edge\Application\msedge.exe`,
		`Mozilla Firefox\firefox.exe`,
		`BraveSoftware\Brave-Browser\Application\brave.exe`,
		`BraveSoftware\Brave-Browser-Beta\Application\brave.exe`,
		`BraveSoftware\Brave-Browser-Nightly\Application\brave.exe`,
		`Vivaldi\Application\vivaldi.exe`,
		`Opera\opera.exe`,
		`Opera GX\opera.exe`,
		`Zen Browser\zen.exe`,
		`LibreWolf\librewolf.exe`,
		`Waterfox\waterfox.exe`,
		`Ablaze Floorp\floorp.exe`,
		`Thorium\Application\thorium.exe`,
		`Yandex\YandexBrowser\Application\browser.exe`,
	}
	for _, root := range progDirs {
		if root == "" {
			continue
		}
		for _, rel := range machineRel {
			exe := filepath.Join(root, rel)
			if fileExists(exe) {
				if info, ok := Classify("", exe, false); ok {
					*out = append(*out, info)
				}
			}
		}
	}

	userLocalRel := []string{
		`Yandex\YandexBrowser\Application\browser.exe`,
		`Google\Chrome\Application\chrome.exe`,
		`Programs\Opera GX\opera.exe`,
		`Programs\Opera\opera.exe`,
		`BraveSoftware\Brave-Browser\Application\brave.exe`,
		`BraveSoftware\Brave-Browser-Beta\Application\brave.exe`,
		`BraveSoftware\Brave-Browser-Nightly\Application\brave.exe`,
		`Vivaldi\Application\vivaldi.exe`,
		`Zen Browser\zen.exe`,
		`Mozilla Firefox\firefox.exe`,
		`Microsoft\WindowsApps\Arc.exe`,
		`Perplexity\Comet\Application\comet.exe`,
		`Thorium\Application\thorium.exe`,
		`Mail.Ru\Atom\Application\atom.exe`,
		`Chromium\Application\chrome.exe`,
	}
	for _, profileDir := range userProfiles() {
		local := filepath.Join(profileDir, "AppData", "Local")
		for _, rel := range userLocalRel {
			exe := filepath.Join(local, rel)
			if fileExists(exe) {
				if info, ok := Classify("", exe, false); ok {
					*out = append(*out, info)
				}
			}
		}
	}
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
