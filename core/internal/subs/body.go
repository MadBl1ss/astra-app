package subs

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// BodyFormat identifies the format of a subscription response body.
type BodyFormat string

const (
	FormatUnknown     BodyFormat = ""
	FormatHTML        BodyFormat = "html"
	FormatXrayJSON    BodyFormat = "xray-json"
	FormatSingBoxJSON BodyFormat = "sing-box-json"
	FormatClashYAML   BodyFormat = "clash-yaml"
	FormatLinks       BodyFormat = "links"
)

// DetectBodyFormat classifies a subscription body (plain or base64-encoded)
// into HTML, Xray JSON, sing-box JSON, Clash/Mihomo YAML, or a share-link list.
// It also returns the cleaned (base64-decoded and JSONC-stripped if applicable) text.
func DetectBodyFormat(body string) (BodyFormat, string) {
	text := strings.TrimSpace(strings.TrimPrefix(body, "\uFEFF"))
	if text == "" {
		return FormatUnknown, ""
	}
	if f, cleaned := detectPlainFormat(text); f != FormatUnknown {
		return f, cleaned
	}
	// Some panels base64-encode even JSON/YAML configs, not just URI lists.
	if !strings.Contains(text, "://") {
		if dec, ok := decodeSubBodyAnyB64(text); ok {
			dec = strings.TrimSpace(strings.TrimPrefix(dec, "\uFEFF"))
			if f, cleaned := detectPlainFormat(dec); f != FormatUnknown {
				return f, cleaned
			}
			if strings.Contains(dec, "://") {
				return FormatLinks, dec
			}
		}
	}
	if strings.Contains(text, "://") {
		return FormatLinks, text
	}
	return FormatUnknown, text
}

func detectPlainFormat(text string) (BodyFormat, string) {
	switch {
	case strings.HasPrefix(text, "<"):
		return FormatHTML, text
	case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") ||
		strings.HasPrefix(text, "//") || strings.HasPrefix(text, "/*"):
		if (strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[")) && json.Valid([]byte(text)) {
			if f := classifyJSON(text); f != FormatUnknown {
				return f, text
			}
		}
		if stripped := strings.TrimSpace(stripJSONC(text)); strings.HasPrefix(stripped, "{") || strings.HasPrefix(stripped, "[") {
			if f := classifyJSON(stripped); f != FormatUnknown {
				return f, stripped
			}
		}
		if looksLikeClashYAML(text) {
			return FormatClashYAML, text
		}
		return FormatUnknown, ""
	case looksLikeClashYAML(text):
		return FormatClashYAML, text
	default:
		return FormatUnknown, ""
	}
}

// stripJSONC strips // line comments, /* ... */ block comments, and trailing
// commas before } or ] outside JSON string literals. Both Xray-core and
// sing-box accept JSONC configs natively.
func stripJSONC(s string) string {
	var noComments strings.Builder
	noComments.Grow(len(s))
	inStr := false
	for i := 0; i < len(s); {
		if inStr {
			c := s[i]
			noComments.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				noComments.WriteByte(s[i+1])
				i += 2
				continue
			}
			if c == '"' {
				inStr = false
			}
			i++
			continue
		}
		if s[i] == '"' {
			inStr = true
			noComments.WriteByte('"')
			i++
			continue
		}
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '/' {
			i += 2
			for i < len(s) && s[i] != '\n' && s[i] != '\r' {
				i++
			}
			continue
		}
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				// Unterminated block comment: return unmodified so json.Valid rejects it.
				return s
			}
			noComments.WriteByte(' ')
			i = i + 2 + end + 2
			continue
		}
		noComments.WriteByte(s[i])
		i++
	}

	raw := noComments.String()
	var out strings.Builder
	out.Grow(len(raw))
	inStr = false
	for i := 0; i < len(raw); {
		if inStr {
			c := raw[i]
			out.WriteByte(c)
			if c == '\\' && i+1 < len(raw) {
				out.WriteByte(raw[i+1])
				i += 2
				continue
			}
			if c == '"' {
				inStr = false
			}
			i++
			continue
		}
		if raw[i] == '"' {
			inStr = true
			out.WriteByte('"')
			i++
			continue
		}
		if raw[i] == ',' {
			j := i + 1
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
				j++
			}
			if j < len(raw) && (raw[j] == '}' || raw[j] == ']') {
				i++
				continue
			}
		}
		out.WriteByte(raw[i])
		i++
	}
	return out.String()
}

func classifyJSON(text string) BodyFormat {
	if !json.Valid([]byte(text)) {
		return FormatUnknown
	}
	if strings.HasPrefix(text, "[") {
		var arr []map[string]any
		if json.Unmarshal([]byte(text), &arr) != nil || len(arr) == 0 {
			return FormatUnknown
		}
		for _, item := range arr {
			if obs, ok := item["outbounds"].([]any); ok {
				if f := classifyOutboundsArray(obs); f != FormatUnknown {
					return f
				}
			}
			if _, ok := item["endpoints"].([]any); ok {
				return FormatSingBoxJSON
			}
			if _, ok := item["protocol"].(string); ok {
				return FormatXrayJSON
			}
			if _, ok := item["type"].(string); ok {
				if hasSingBoxServerHint(item) {
					return FormatSingBoxJSON
				}
			}
		}
		return FormatUnknown
	}

	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) != nil {
		return FormatUnknown
	}
	if obs, ok := obj["outbounds"].([]any); ok {
		if f := classifyOutboundsArray(obs); f != FormatUnknown {
			return f
		}
	}
	if _, ok := obj["endpoints"].([]any); ok {
		return FormatSingBoxJSON
	}
	if _, ok := obj["protocol"].(string); ok && obj["settings"] != nil {
		return FormatXrayJSON
	}
	if _, ok := obj["type"].(string); ok && hasSingBoxServerHint(obj) {
		return FormatSingBoxJSON
	}
	return FormatUnknown
}

func classifyOutboundsArray(obs []any) BodyFormat {
	for _, raw := range obs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := m["protocol"].(string); ok {
			return FormatXrayJSON
		}
		if _, ok := m["type"].(string); ok {
			return FormatSingBoxJSON
		}
	}
	return FormatUnknown
}

func hasSingBoxServerHint(m map[string]any) bool {
	_, hasServer := m["server"]
	_, hasPeers := m["peers"]
	_, hasLocal := m["local_address"]
	return hasServer || hasPeers || hasLocal
}

// ParseBody parses any supported subscription body format (share-link list,
// Xray JSON, sing-box JSON, Clash/Mihomo YAML) into validated, tagged servers.
func ParseBody(body, prefix string, used map[string]int, useXray bool) ([]Server, []Skipped) {
	kind, text := DetectBodyFormat(body)
	switch kind {
	case FormatXrayJSON:
		return parseXrayJSON(text, prefix, used, useXray)
	case FormatSingBoxJSON:
		return parseSingBoxJSON(text, prefix, used, useXray)
	case FormatClashYAML:
		return parseClashYAML(text, prefix, used, useXray)
	case FormatLinks:
		return ParseLinks(SplitLinks(text), prefix, used, useXray)
	default:
		return nil, nil
	}
}

// hasUsableConfig reports whether a JSON or YAML subscription body yields at
// least one valid server for the given engine mode.
func hasUsableConfig(body string, useXray bool) bool {
	srvs, _ := ParseBody(body, "", ReservedTags(), useXray)
	return len(srvs) > 0
}

func decodeSubBodyAnyB64(s string) (string, bool) {
	compact := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(s)
	if compact == "" {
		return "", false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(compact); err == nil && utf8.Valid(b) {
			return string(b), true
		}
	}
	return "", false
}
