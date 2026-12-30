package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestLocalShortPasswordPolicyAndLoopbackGuard(t *testing.T) {
	origAddr := address
	t.Cleanup(func() { address = origAddr })
	address = "127.0.0.1:8787"

	// Default mode keeps strict 16-byte requirement.
	if _, err := configFrom(func(k string) string {
		if k == "APP_PASSWORD" {
			return "Syn8Pass"
		}
		return ""
	}); err == nil {
		t.Fatal("default mode must reject 8-char password")
	}
	if _, err := configFrom(func(k string) string {
		if k == "APP_PASSWORD" {
			return "123456789012345" // 15 bytes
		}
		return ""
	}); err == nil {
		t.Fatal("default mode must reject 15-byte password")
	}
	cfg16, err := configFrom(func(k string) string {
		if k == "APP_PASSWORD" {
			return "synthetic-16byte"
		}
		return ""
	})
	check(t, err)
	if cfg16.localShortPassword || cfg16.provider != "offline" {
		t.Fatalf("unexpected default 16-byte config: %+v", cfg16)
	}

	// Explicit 127.0.0.1 local short password mode accepts >= 8 runes.
	for _, tc := range []struct {
		name string
		pw   string
		ok   bool
	}{
		{"empty_blocked", "", false},
		{"7_chars_blocked", "Syn7Pas", false},
		{"spaces_only_blocked", "        ", false},
		{"newline_control_blocked", "Syn8Pass\n", false},
		{"nul_control_blocked", "Syn8\x00Pas", false},
		{"8_ascii_chars_allowed", "Syn8Pass", true},
		{"8_cjk_chars_allowed", "拾页本机合成密码", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := configFrom(func(k string) string {
				switch k {
				case "ALLOW_LOCAL_SHORT_PASSWORD":
					return "1"
				case "APP_PASSWORD":
					return tc.pw
				}
				return ""
			})
			if tc.ok && err != nil {
				t.Fatalf("expected valid password %q, got error: %v", tc.pw, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("expected error for password %q, got config %+v", tc.pw, c)
			}
			if tc.ok && (!c.localShortPassword || c.provider != "offline") {
				t.Fatalf("expected localShortPassword=true and offline provider, got %+v", c)
			}
		})
	}

	// Non-127.0.0.1 listen address must NEVER allow short password mode.
	for _, nonLocal := range []string{"0.0.0.0:8787", "192.168.1.20:8787", "[::]:8787", "localhost:8787"} {
		address = nonLocal
		if _, err := configFrom(func(k string) string {
			switch k {
			case "ALLOW_LOCAL_SHORT_PASSWORD":
				return "1"
			case "APP_PASSWORD":
				return "Syn8Pass"
			}
			return ""
		}); err == nil {
			t.Fatalf("non-127.0.0.1 address %q must reject short password mode", nonLocal)
		}
	}
}

func TestLocalShortPasswordAuthRateLimitAndCompatibleSettings(t *testing.T) {
	origAddr := address
	t.Cleanup(func() { address = origAddr })
	address = "127.0.0.1:8787"

	t.Setenv("ALLOW_COMPATIBLE", "1")
	t.Setenv("ALLOW_REMOTE", "1")

	var gotPaths []string
	var gotAuth string
	var gotJSONMode bool
	var gotPromptHasJSON bool
	mockDeepSeek := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		gotAuth = r.Header.Get("Authorization")
		var reqBody struct {
			Model          string              `json:"model"`
			Stream         bool                `json:"stream"`
			Messages       []map[string]string `json:"messages"`
			ResponseFormat map[string]string   `json:"response_format"`
		}
		check(t, json.NewDecoder(r.Body).Decode(&reqBody))
		gotJSONMode = reqBody.ResponseFormat["type"] == "json_object" && !reqBody.Stream
		for _, m := range reqBody.Messages {
			if strings.Contains(strings.ToUpper(m["content"]), "JSON") {
				gotPromptHasJSON = true
			}
		}
		send(w, 200, map[string]any{
			"choices": []any{
				map[string]any{
					"message": map[string]string{
						"content": `{"summary":"合成测试中文摘要内容用于校验兼容接口响应。","tags":["兼容","摘要","测试"],"category":"技术","key_points":["验证兼容端点拼接"]}`,
					},
				},
			},
		})
	}))
	defer mockDeepSeek.Close()

	c, err := configFrom(func(k string) string {
		switch k {
		case "ALLOW_LOCAL_SHORT_PASSWORD":
			return "1"
		case "APP_PASSWORD":
			return "Syn8Pass"
		}
		return ""
	})
	check(t, err)
	c.path = ""
	a := fixture(t, c)
	h := a.routes()

	// 1. Auth, wrong username, rate limit and origin/header guards all stay active.
	for i := 1; i <= 6; i++ {
		req := httptest.NewRequest("GET", "http://"+address+"/api/stats", nil)
		req.RemoteAddr = "127.0.0.1:41001"
		if i == 1 {
			req.SetBasicAuth("wronguser", "Syn8Pass")
		} else {
			req.SetBasicAuth("reader", "WrongPwd")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		want := 401
		if i == 6 {
			want = 429
		}
		if rec.Code != want {
			t.Fatalf("attempt %d: got %d, want %d", i, rec.Code, want)
		}
	}

	// Cross-origin request still rejected with 403.
	crossReq := httptest.NewRequest("POST", "http://"+address+"/api/settings", strings.NewReader(`{}`))
	crossReq.RemoteAddr = "127.0.0.2:41002"
	crossReq.Header.Set("Origin", "https://evil.example")
	crossReq.Header.Set("X-Shiori-AI", "1")
	crossReq.SetBasicAuth("reader", "Syn8Pass")
	crossRec := httptest.NewRecorder()
	h.ServeHTTP(crossRec, crossReq)
	if crossRec.Code != 403 {
		t.Fatalf("expected 403 for cross-origin, got %d", crossRec.Code)
	}

	// 2. Valid login with 8-char password succeeds and reports startup opt-in flags.
	getReq := httptest.NewRequest("GET", "http://"+address+"/api/settings", nil)
	getReq.RemoteAddr = "127.0.0.2:41002"
	getReq.SetBasicAuth("reader", "Syn8Pass")
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != 200 {
		t.Fatalf("GET /api/settings got %d %s", getRec.Code, getRec.Body.String())
	}
	var gotSettings struct {
		Provider        string `json:"provider"`
		Demo            bool   `json:"demo"`
		AllowCompatible bool   `json:"allow_compatible"`
		AllowRemote     bool   `json:"allow_remote"`
		HasKey          bool   `json:"has_key"`
	}
	check(t, json.Unmarshal(getRec.Body.Bytes(), &gotSettings))
	if gotSettings.Demo || gotSettings.Provider != "offline" || !gotSettings.AllowCompatible || !gotSettings.AllowRemote {
		t.Fatalf("unexpected settings payload: %+v", gotSettings)
	}

	// 3. Test model endpoint with both base URL formats (root and /v1) against local mock.
	postWithIP := func(path string, payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "http://"+address+"/api/"+path, bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.2:41002"
		req.Header.Set("X-Shiori-AI", "1")
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth("reader", "Syn8Pass")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, suffix := range []string{"", "/v1"} {
		rec := postWithIP("test/model", map[string]any{
			"provider":         "compatible",
			"endpoint":         mockDeepSeek.URL + suffix,
			"model":            "deepseek-chat",
			"key":              "sk-synthetic-test-only",
			"allow_compatible": true,
			"allow_remote":     false,
		})
		if rec.Code != 204 {
			t.Fatalf("test/model with suffix %q failed: %d %s", suffix, rec.Code, rec.Body.String())
		}
	}
	if len(gotPaths) != 2 || gotPaths[0] != "/chat/completions" || gotPaths[1] != "/v1/chat/completions" {
		t.Fatalf("unexpected compatible endpoint paths: %v", gotPaths)
	}
	if gotAuth != "Bearer sk-synthetic-test-only" || !gotJSONMode || !gotPromptHasJSON {
		t.Fatalf("unexpected compatible request details: auth=%q jsonMode=%v promptHasJSON=%v", gotAuth, gotJSONMode, gotPromptHasJSON)
	}

	// 4. Saving DeepSeek-format remote HTTPS settings (no external network call) validates dual flags.
	for _, endpoint := range []string{"https://api.deepseek.com", "https://api.deepseek.com/v1"} {
		// Without allow_remote=true -> 400
		rec := postWithIP("settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         endpoint,
			"model":            "deepseek-chat",
			"key":              "sk-synthetic-test-only",
			"allow_compatible": true,
			"allow_remote":     false,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 without allow_remote for %s, got %d", endpoint, rec.Code)
		}
		// With both allow_compatible=true and allow_remote=true -> 204
		rec = postWithIP("settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         endpoint,
			"model":            "deepseek-chat",
			"key":              "sk-synthetic-test-only",
			"allow_compatible": true,
			"allow_remote":     true,
		})
		if rec.Code != 204 {
			t.Fatalf("expected 204 saving %s under 8-char local mode, got %d %s", endpoint, rec.Code, rec.Body.String())
		}
	}

	// Verify GET /api/settings never leaks key plaintext and reflects saved endpoint.
	getRec2 := httptest.NewRequest("GET", "http://"+address+"/api/settings", nil)
	getRec2.RemoteAddr = "127.0.0.2:41002"
	getRec2.SetBasicAuth("reader", "Syn8Pass")
	res2 := httptest.NewRecorder()
	h.ServeHTTP(res2, getRec2)
	if res2.Code != 200 || strings.Contains(res2.Body.String(), "sk-synthetic-test-only") {
		t.Fatalf("settings response leaked secret or failed: %d %s", res2.Code, res2.Body.String())
	}
	if !strings.Contains(res2.Body.String(), `"has_key":true`) || !strings.Contains(res2.Body.String(), `"endpoint":"https://api.deepseek.com/v1"`) {
		t.Fatalf("unexpected saved settings response: %s", res2.Body.String())
	}
}

func TestReadMaskedFromUnitsAndConfirmation(t *testing.T) {
	// Type "AbcX\b12345\r" -> should yield "Abc12345" and echo only asterisks/backspaces, never plaintext.
	seq := utf16.Encode([]rune("AbcX\b12345\r"))
	idx := 0
	var out bytes.Buffer
	got, err := readMaskedFromUnits(func() (uint16, error) {
		if idx >= len(seq) {
			return 0, io.EOF
		}
		u := seq[idx]
		idx++
		return u, nil
	}, &out)
	check(t, err)
	if got != "Abc12345" {
		t.Fatalf("got %q, want Abc12345", got)
	}
	if strings.Contains(out.String(), "Abc") || !strings.Contains(out.String(), "****\b \b*****") {
		t.Fatalf("unexpected masked output: %q", out.String())
	}

	// Ctrl+C cancels cleanly.
	cancelSeq := []uint16{'a', 0x03}
	cIdx := 0
	out.Reset()
	_, err = readMaskedFromUnits(func() (uint16, error) {
		u := cancelSeq[cIdx]
		cIdx++
		return u, nil
	}, &out)
	if !errors.Is(err, errPromptCancelled) {
		t.Fatalf("expected errPromptCancelled, got %v", err)
	}

	// Confirmation retries on short password and mismatch, then succeeds on matching 8-char password.
	inputs := []string{"short7", "Syn8Pass", "Mismatch", "Syn8Pass", "Syn8Pass"}
	pos := 0
	out.Reset()
	confirmed, err := promptPasswordConfirmed(func(string) (string, error) {
		v := inputs[pos]
		pos++
		return v, nil
	}, &out, true)
	check(t, err)
	if confirmed != "Syn8Pass" || pos != len(inputs) {
		t.Fatalf("confirmed=%q pos=%d", confirmed, pos)
	}
	if strings.Contains(out.String(), "Syn8Pass") {
		t.Fatalf("prompt output leaked password: %q", out.String())
	}
}
