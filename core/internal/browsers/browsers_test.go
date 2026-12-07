package browsers

import (
	"testing"

	"strelka/proto"
)

func TestParseCommandPath(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`"C:\Program Files\Google\Chrome\Application\chrome.exe" -- "%1"`, `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{`C:\Program Files\Mozilla Firefox\firefox.exe -osint -url "%1"`, `C:\Program Files\Mozilla Firefox\firefox.exe`},
		{`  "C:\Users\Dan\AppData\Local\Yandex\YandexBrowser\Application\browser.exe"  `, `C:\Users\Dan\AppData\Local\Yandex\YandexBrowser\Application\browser.exe`},
		{"/usr/bin/firefox %u", "/usr/bin/firefox"},
		{"", ""},
	}
	for _, c := range cases {
		if got := ParseCommandPath(c.in); got != c.want {
			t.Errorf("ParseCommandPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestClassify(t *testing.T) {
	if _, ok := Classify("Internet Explorer", `C:\Program Files\Internet Explorer\iexplore.exe`, true); ok {
		t.Error("Internet Explorer should be skipped")
	}
	if _, ok := Classify("", `C:\SomeApp\browser.exe`, false); ok {
		t.Error("non-Yandex browser.exe should not match Yandex")
	}
	y, ok := Classify("", `C:\Users\Dan\AppData\Local\Yandex\YandexBrowser\Application\browser.exe`, false)
	if !ok || y.ID != "yandex" || y.Process != "browser.exe" {
		t.Errorf("Yandex classify: %+v ok=%v", y, ok)
	}
	gx, ok := Classify("", `C:\Users\Dan\AppData\Local\Programs\Opera GX\opera.exe`, false)
	if !ok || gx.ID != "operagx" || gx.Name != "Opera GX" {
		t.Errorf("Opera GX classify: %+v ok=%v", gx, ok)
	}
	op, ok := Classify("Opera Stable", `C:\Users\Dan\AppData\Local\Programs\Opera\opera.exe`, true)
	if !ok || op.ID != "opera" || op.Name != "Opera" {
		t.Errorf("Opera classify: %+v ok=%v", op, ok)
	}
	gen, ok := Classify("Custom Browser", `C:\Apps\custom\mybrowser.exe`, true)
	if !ok || gen.ID != "generic" || gen.Name != "Custom Browser" || gen.Process != "mybrowser.exe" {
		t.Errorf("generic browser classify: %+v ok=%v", gen, ok)
	}
}

func TestDedupeAndSort(t *testing.T) {
	list := []proto.BrowserInfo{
		{ID: "firefox", Name: "Firefox", Process: "firefox.exe", Path: `C:\PF\firefox.exe`},
		{ID: "generic", Name: "Chrome Beta", Process: "chrome.exe", Path: `C:\Beta\chrome.exe`},
		{ID: "chrome", Name: "Google Chrome", Process: "Chrome.exe", Path: `C:\PF\chrome.exe`},
		{ID: "yandex", Name: "Яндекс Браузер", Process: "browser.exe", Path: `C:\Yandex\browser.exe`},
	}
	got := DedupeAndSort(list)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(got), got)
	}
	if got[0].ID != "chrome" || got[1].ID != "yandex" || got[2].ID != "firefox" {
		t.Errorf("unexpected order: %+v", got)
	}
}

func TestFindSmoke(t *testing.T) {
	found := Find()
	for _, b := range found {
		t.Logf("detected: id=%s name=%q process=%s path=%s", b.ID, b.Name, b.Process, b.Path)
		if b.ID == "" || b.Name == "" || b.Process == "" {
			t.Errorf("incomplete browser entry: %+v", b)
		}
	}
}
