package confgen

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"strelka/internal/testjson"
	"strelka/proto"
)

// Different answers let the real engine tell us which DNS server it chose.
// The Clash API sends the same queries before and after a live mode switch.
const (
	localAnswer = "192.0.2.1"
	proxyAnswer = "192.0.2.2"
)

var dnsCases = []struct{ name, protected, split, global string }{
	{"de.example.com", localAnswer, localAnswer, localAnswer},         // VPN server
	{"files.steamcontent.com", localAnswer, localAnswer, localAnswer}, // direct list
	{"api.discord.com", proxyAnswer, proxyAnswer, proxyAnswer},        // VPN list
	{"youtube.com", proxyAnswer, proxyAnswer, proxyAnswer},            // auto-list
	{"web.example.org", proxyAnswer, localAnswer, proxyAnswer},
	{"web.example.ru", proxyAnswer, localAnswer, proxyAnswer},
	{"nas", localAnswer, localAnswer, proxyAnswer},
	{"printer.local", localAnswer, localAnswer, proxyAnswer},
	{"router.lan", localAnswer, localAnswer, proxyAnswer},
	{"nas.home.arpa", localAnswer, localAnswer, proxyAnswer},
	{"20.1.31.172.in-addr.arpa", localAnswer, localAnswer, proxyAnswer},
	{"20.1.32.172.in-addr.arpa", proxyAnswer, localAnswer, proxyAnswer},
}

// Keep preferred_by looking at the real local transport. Only the answers
// come from the two offline hosts tables, so no DNS request leaves the test.
func withDNSFixtures(t *testing.T, raw []byte) []byte {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	dns := cfg["dns"].(map[string]any)
	for tag, addr := range map[string]string{"dns-direct": localAnswer, "dns-proxy": proxyAnswer} {
		hosts := map[string]string{}
		for _, tc := range dnsCases {
			hosts[tc.name] = addr
		}
		dns["servers"] = append(dns["servers"].([]any), map[string]any{
			"type": "hosts", "tag": "test-" + tag, "predefined": hosts,
		})
	}
	for _, item := range dns["rules"].([]any) {
		rule := item.(map[string]any)
		rule["server"] = "test-" + rule["server"].(string)
	}
	dns["final"] = "test-" + dns["final"].(string)
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func checkDNSAnswers(t *testing.T, ctx context.Context, in Input, mode string) {
	t.Helper()
	for _, tc := range dnsCases {
		want := tc.protected
		if mode == ClashGlobal {
			want = tc.global
		} else if in.SmartDNS == proto.SmartDNSSplit {
			want = tc.split
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+in.Controller+"/dns/query?type=A&name="+tc.name, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+in.Secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := testjson.Get(data, "Answer.0.data"); got != want {
			t.Errorf("%s %s: %s, want %s, got %s", in.SmartDNS, mode, tc.name, want, data)
		}
	}
}
