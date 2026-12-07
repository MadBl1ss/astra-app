package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strelka/internal/confgen"
	"strelka/proto"
)

func TestAutoListsUpdateAndNotModified(t *testing.T) {
	paths := emptyData(t)
	// Read the real bundled .srs bytes so we have valid binary payloads even if
	// a real sing-box binary happens to exist in paths.Engines.
	if err := confgen.WriteAutoLists(paths.RulesDir()); err != nil {
		t.Fatal(err)
	}
	insideOrig, err := os.ReadFile(confgen.AutoListFile(paths.RulesDir(), "itdog-inside"))
	if err != nil {
		t.Fatal(err)
	}
	aiOrig, err := os.ReadFile(confgen.AutoListFile(paths.RulesDir(), "itdog-google-ai"))
	if err != nil {
		t.Fatal(err)
	}
	// Backdate initial files so we can verify UpdatedAt moves forward cleanly.
	old := time.Now().Add(-18 * 24 * time.Hour).Truncate(time.Second)
	for _, tag := range confgen.AutoLists() {
		if err := os.Chtimes(confgen.AutoListFile(paths.RulesDir(), tag), old, old); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seenETags := map[string][]string{}
	var callNum atomic.Int32

	r := startRigWith(t, paths, "ok", func(o *Options) {
		o.AutoListFetch = func(_ context.Context, src confgen.AutoListSource, etag, _ string, _ *url.URL) (AutoListFetched, error) {
			mu.Lock()
			seenETags[src.Tag] = append(seenETags[src.Tag], etag)
			mu.Unlock()
			n := callNum.Add(1)
			if n <= 2 {
				// First update: replace itdog-inside with aiOrig (valid SRS, different content)
				// and leave itdog-google-ai unchanged.
				if src.Tag == "itdog-inside" {
					return AutoListFetched{Data: aiOrig, ETag: `"v2-inside"`}, nil
				}
				return AutoListFetched{Data: aiOrig, ETag: `"v1-ai"`}, nil
			}
			// Second update: upstream answers 304 Not Modified.
			return AutoListFetched{ETag: etag, NotModified: true}, nil
		}
	})

	// Before update: rules.get reflects the 18-day-old file.
	var before proto.RulesGetResult
	r.call(proto.MethodRulesGet, nil, &before)
	if len(before.Auto) != 2 || before.Auto[0].UpdatedAt == nil || time.Since(*before.Auto[0].UpdatedAt) < 10*24*time.Hour {
		t.Fatalf("expected stale initial auto-lists, got %+v", before.Auto)
	}

	// Manual refresh updates itdog-inside on disk and advances UpdatedAt for both.
	var res1 proto.RulesAutoUpdateResult
	r.call(proto.MethodRulesUpdateAuto, nil, &res1)
	if !res1.Updated {
		t.Fatalf("expected Updated=true on first refresh: %+v", res1)
	}
	if len(res1.Auto) != 2 {
		t.Fatalf("expected 2 auto-lists, got %+v", res1.Auto)
	}
	for _, al := range res1.Auto {
		if al.UpdatedAt == nil || time.Since(*al.UpdatedAt) > time.Minute {
			t.Errorf("%s: UpdatedAt did not refresh: %v", al.Tag, al.UpdatedAt)
		}
	}
	gotInside, err := os.ReadFile(confgen.AutoListFile(paths.RulesDir(), "itdog-inside"))
	if err != nil || !bytes.Equal(gotInside, aiOrig) || bytes.Equal(gotInside, insideOrig) {
		t.Errorf("itdog-inside was not updated on disk (len=%d)", len(gotInside))
	}

	// Second manual refresh sends saved ETags and does not rewrite files on 304.
	var res2 proto.RulesAutoUpdateResult
	r.call(proto.MethodRulesUpdateAuto, nil, &res2)
	if res2.Updated {
		t.Errorf("expected Updated=false on 304, got %+v", res2)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := seenETags["itdog-inside"]; len(got) < 2 || got[1] != `"v2-inside"` {
		t.Errorf("expected second request to send ETag, got %v", got)
	}
}

func TestAutoListsRejectCorruptPayload(t *testing.T) {
	paths := emptyData(t)
	if err := confgen.WriteAutoLists(paths.RulesDir()); err != nil {
		t.Fatal(err)
	}
	orig, err := os.ReadFile(confgen.AutoListFile(paths.RulesDir(), "itdog-inside"))
	if err != nil {
		t.Fatal(err)
	}

	r := startRigWith(t, paths, "ok", func(o *Options) {
		o.AutoListFetch = func(_ context.Context, _ confgen.AutoListSource, _, _ string, _ *url.URL) (AutoListFetched, error) {
			return AutoListFetched{Data: []byte("<html>502 Bad Gateway</html>")}, nil
		}
	})

	err = r.tryCall(proto.MethodRulesUpdateAuto, nil, nil)
	var pe *proto.Error
	if !errors.As(err, &pe) || pe.Code != proto.CodeFetchFailed {
		t.Fatalf("expected CodeFetchFailed for corrupt SRS, got %v", err)
	}
	after, err := os.ReadFile(confgen.AutoListFile(paths.RulesDir(), "itdog-inside"))
	if err != nil || !bytes.Equal(orig, after) {
		t.Errorf("corrupt download overwrote existing auto-list")
	}
}

func TestDefaultAutoListFetchHTTP(t *testing.T) {
	payload := []byte{'S', 'R', 'S', 3, 1, 2, 3, 4}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"abc"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"abc"`)
		w.Write(payload)
	}))
	defer srv.Close()

	src := confgen.AutoListSource{Tag: "itdog-inside", URL: srv.URL}
	got, err := DefaultAutoListFetch(context.Background(), src, "", "", nil)
	if err != nil || got.NotModified || got.ETag != `"abc"` || !bytes.Equal(got.Data, payload) {
		t.Fatalf("first fetch: got=%+v err=%v", got, err)
	}
	got2, err := DefaultAutoListFetch(context.Background(), src, got.ETag, "", nil)
	if err != nil || !got2.NotModified {
		t.Fatalf("conditional fetch: got=%+v err=%v", got2, err)
	}
}

func TestRulesBrowsersRPC(t *testing.T) {
	want := []proto.BrowserInfo{
		{ID: "chrome", Name: "Google Chrome", Process: "chrome.exe", Path: `C:\Chrome\chrome.exe`},
		{ID: "yandex", Name: "Яндекс Браузер", Process: "browser.exe", Path: `C:\Yandex\browser.exe`},
	}
	r := startRigWith(t, emptyData(t), "ok", func(o *Options) {
		o.FindBrowsers = func() []proto.BrowserInfo { return want }
	})
	var res proto.RulesBrowsersResult
	r.call(proto.MethodRulesBrowsers, nil, &res)
	if len(res.Browsers) != 2 || res.Browsers[0].ID != "chrome" || res.Browsers[1].ID != "yandex" {
		t.Fatalf("rules.browsers: got %+v, want %+v", res.Browsers, want)
	}
}
