package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInterleaveIPs(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("216.239.32.21"),
		netip.MustParseAddr("216.239.32.21"),
		netip.MustParseAddr("216.239.34.21"),
		netip.MustParseAddr("2001:4860:4802:36::15"),
		netip.MustParseAddr("2001:4860:4802:34::15"),
	}
	got := interleaveIPs(ips)
	if len(got) != 4 || !got[0].Is6() || !got[1].Is4() || !got[2].Is6() || !got[3].Is4() {
		t.Fatalf("unexpected interleave order: %v", got)
	}
}

func TestPublicBlocksPrivateAndReserved(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1", "::1", "10.0.0.1", "192.168.1.1", "169.254.169.254",
		"198.18.0.1", "100.64.0.1", "168.63.129.16", "fe80::1", "fc00::1",
		"0.0.0.1", "2001:db8::1", "2002::1", "3fff::1",
	}
	for _, s := range blockedIPs {
		if public(netip.MustParseAddr(s)) {
			t.Fatalf("expected %s to be blocked", s)
		}
	}
	for _, s := range []string{"216.239.32.21", "2001:4860:4802:36::15", "93.184.216.34"} {
		if !public(netip.MustParseAddr(s)) {
			t.Fatalf("expected %s to be public", s)
		}
	}
}

func TestWebURLValidation(t *testing.T) {
	okURLs := []string{
		"https://go.dev/doc/comment",
		"https://go.dev:443/doc/effective_go",
		"http://example.org/page",
		"http://example.org:80/page",
	}
	for _, raw := range okURLs {
		u, err := url.Parse(raw)
		if err != nil || !webURL(u) {
			t.Fatalf("expected valid webURL: %s", raw)
		}
	}
	badURLs := []string{
		"file:///etc/passwd",
		"https://go.dev:8443/doc",
		"https://" + "u" + ":" + "p@go.dev/doc",
		"http://example.org:8080/",
		"ftp://example.org/file",
	}
	for _, raw := range badURLs {
		u, _ := url.Parse(raw)
		if webURL(u) {
			t.Fatalf("expected invalid webURL: %s", raw)
		}
	}
}

func TestFetchArticleBlocksSSRF(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct {
		raw  string
		want error
	}{
		{"http://127.0.0.1/api/stats", errFetchBlocked},
		{"http://127.0.0.1:8787/api/stats", errFetchURL},
		{"http://[::1]/", errFetchBlocked},
		{"http://169.254.169.254/latest/meta-data/", errFetchBlocked},
		{"file:///etc/passwd", errFetchURL},
		{"https://" + "u" + ":" + "p@go.dev/doc/comment", errFetchURL},
	} {
		_, err := fetchArticle(ctx, tc.raw)
		if !errors.Is(err, tc.want) {
			t.Fatalf("url %s: got %v, want %v", tc.raw, err, tc.want)
		}
	}
}

func TestRedirectPolicy(t *testing.T) {
	httpsReq, _ := http.NewRequest("GET", "https://example.org/a", nil)
	httpNext, _ := http.NewRequest("GET", "http://example.org/b", nil)
	httpNext.Header.Set("Referer", "https://example.org/a")
	if err := redirect(httpNext, []*http.Request{httpsReq}); !errors.Is(err, errFetchRedirect) {
		t.Fatalf("expected downgrade rejection, got %v", err)
	}
	httpsNext, _ := http.NewRequest("GET", "https://example.org/b", nil)
	httpsNext.Header.Set("Referer", "https://example.org/a")
	if err := redirect(httpsNext, []*http.Request{httpsReq}); err != nil {
		t.Fatalf("expected valid https redirect, got %v", err)
	}
	if httpsNext.Header.Get("Referer") != "" {
		t.Fatal("expected Referer header to be stripped on redirect")
	}
	if err := redirect(httpsNext, make([]*http.Request, 6)); !errors.Is(err, errFetchRedirect) {
		t.Fatalf("expected too many redirects rejection, got %v", err)
	}
}

func TestParseFetchedContentEncodingAndFallback(t *testing.T) {
	pageURL, _ := url.Parse("https://example.org/doc")

	t.Run("late UTF-8 meta after 2KB head is preserved", func(t *testing.T) {
		pad := strings.Repeat("<!-- head padding -->", 120)
		htmlDoc := "<!doctype html><html><head>" + pad + `<meta charset="utf-8"><title>中文文档标题</title></head><body><main><p>这是一段在较大头部之后的中文正文内容，不应被误判为西欧编码。</p></main></body></html>`
		item, err := parseFetchedContent([]byte(htmlDoc), "text/html", pageURL, pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if item.Title != "中文文档标题" || !strings.Contains(item.Body, "不应被误判为西欧编码") {
			t.Fatalf("unexpected parsed item: %+v", item)
		}
	})

	t.Run("GBK page with meta charset decodes cleanly", func(t *testing.T) {
		// GBK bytes for "中文标题" and "简体中文正文内容测试"
		gbkTitle := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB1, 0xEA, 0xCC, 0xE2}
		gbkBody := []byte{0xBC, 0xF2, 0xCC, 0xE5, 0xD6, 0xD0, 0xCE, 0xC4, 0xD5, 0xFD, 0xCE, 0xC4, 0xC4, 0xDA, 0xC8, 0xDD, 0xB2, 0xE2, 0xCA, 0xD4}
		var raw bytes.Buffer
		raw.WriteString(`<!doctype html><html><head><meta http-equiv="Content-Type" content="text/html; charset=gbk"><title>`)
		raw.Write(gbkTitle)
		raw.WriteString(`</title></head><body><article><p>`)
		raw.Write(gbkBody)
		raw.WriteString(`</p></article></body></html>`)

		item, err := parseFetchedContent(raw.Bytes(), "text/html", pageURL, pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if item.Title != "中文标题" || !strings.Contains(item.Body, "简体中文正文内容测试") {
			t.Fatalf("unexpected GBK item: %+v", item)
		}
	})

	t.Run("short minimal HTML falls back cleanly instead of 422", func(t *testing.T) {
		minimal := `<!doctype html><html><head><title>Example Domain</title></head><body><div><h1>Example Domain</h1><p>This domain is for use in illustrative examples in documents.</p></div></body></html>`
		item, err := parseFetchedContent([]byte(minimal), "text/html; charset=utf-8", pageURL, pageURL)
		if err != nil {
			t.Fatalf("expected fallback extraction to succeed, got %v", err)
		}
		if item.Title != "Example Domain" || !strings.Contains(item.Body, "illustrative examples") {
			t.Fatalf("unexpected minimal item: %+v", item)
		}
	})

	t.Run("missing Content-Type sniffs HTML and markdown succeeds", func(t *testing.T) {
		md := "# 标题\n\n第一段 Markdown 正文。"
		item, err := parseFetchedContent([]byte(md), "text/markdown; charset=utf-8", pageURL, pageURL)
		if err != nil || !strings.Contains(item.Body, "Markdown 正文") {
			t.Fatalf("expected markdown success: %+v %v", item, err)
		}
		sniffedHTML := "<!doctype html><html><head><title>嗅探页</title></head><body><main><p>无响应头类型时的 HTML 正文。</p></main></body></html>"
		item, err = parseFetchedContent([]byte(sniffedHTML), "", pageURL, pageURL)
		if err != nil || item.Title != "嗅探页" || !strings.Contains(item.Body, "HTML 正文") {
			t.Fatalf("expected sniffed HTML success: %+v %v", item, err)
		}
	})

	t.Run("empty SPA shell and unsupported MIME return expected errors", func(t *testing.T) {
		spa := `<!doctype html><html><head><title>SPA</title><script>window.x=1</script></head><body><div id="app"></div></body></html>`
		if _, err := parseFetchedContent([]byte(spa), "text/html", pageURL, pageURL); !errors.Is(err, errFetchReadable) {
			t.Fatalf("expected errFetchReadable, got %v", err)
		}
		if _, err := parseFetchedContent([]byte("%PDF-1.7"), "application/pdf", pageURL, pageURL); !errors.Is(err, errFetchStatus) {
			t.Fatalf("expected errFetchStatus, got %v", err)
		}
	})
}

func TestFetchArticleWithClientHTTPScenarios(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><title>测试页</title></head><body><main><p>可提取的测试正文。</p></main></body></html>`))
		case "/empty":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body><script>console.log(1)</script></body></html>`))
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(bytes.Repeat([]byte("a"), (4<<20)+10))
		case "/err":
			w.WriteHeader(502)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	item, err := fetchArticleWithClient(ctx, srv.URL+"/ok", srv.Client(), false)
	if err != nil || item.Title != "测试页" || !strings.Contains(item.Body, "可提取的测试正文") {
		t.Fatalf("unexpected /ok result: %+v %v", item, err)
	}
	if _, err := fetchArticleWithClient(ctx, srv.URL+"/empty", srv.Client(), false); !errors.Is(err, errFetchReadable) {
		t.Fatalf("expected errFetchReadable, got %v", err)
	}
	if _, err := fetchArticleWithClient(ctx, srv.URL+"/big", srv.Client(), false); !errors.Is(err, errFetchTooLarge) {
		t.Fatalf("expected errFetchTooLarge, got %v", err)
	}
	if _, err := fetchArticleWithClient(ctx, srv.URL+"/err", srv.Client(), false); !errors.Is(err, errFetchStatus) {
		t.Fatalf("expected errFetchStatus, got %v", err)
	}
}

func TestExtractOfflineSummary(t *testing.T) {
	a := extract("第一句中文正文。第二句补充说明！第三句核心结论？第四句略过。")
	if a.Category != "离线摘录" || len(a.Points) != 3 || a.Summary == "" {
		t.Fatalf("unexpected extract output: %+v", a)
	}
}

func TestBookAPI422ClearMessages(t *testing.T) {
	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()
	req := httptest.NewRequest("POST", "http://"+address+"/api/books", strings.NewReader(`{"url":"http://127.0.0.1/secret"}`))
	req.Header.Set("X-Shiori-AI", "1")
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("reader", a.cfg.password)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 422 {
		t.Fatalf("expected 422, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct{ Error string }
	check(t, json.Unmarshal(rec.Body.Bytes(), &out))
	if !strings.Contains(out.Error, "非公网") {
		t.Fatalf("expected clear SSRF reason in 422 error, got %q", out.Error)
	}
}

func TestSettingsDualValidation(t *testing.T) {
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"summary":"测试摘要","tags":["一","二","三"],"category":"技术","key_points":["甲"]}`}}}})
	}))
	defer modelSrv.Close()

	postJSON := func(a *app, path string, payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "http://"+address+"/api/"+path, bytes.NewReader(raw))
		req.Header.Set("X-Shiori-AI", "1")
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth("reader", a.cfg.password)
		rec := httptest.NewRecorder()
		a.routes().ServeHTTP(rec, req)
		return rec
	}

	t.Run("ALLOW_COMPATIBLE=1 still rejects allow_compatible=false in body", func(t *testing.T) {
		t.Setenv("ALLOW_COMPATIBLE", "1")
		a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})

		// Body has allow_compatible: false -> must reject 400
		rec := postJSON(a, "settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         modelSrv.URL + "/v1",
			"model":            "demo-model",
			"allow_compatible": false,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 when body allow_compatible=false, got %d %s", rec.Code, rec.Body.String())
		}

		// Test endpoint also rejects allow_compatible: false -> must reject 400
		rec = postJSON(a, "test/model", map[string]any{
			"provider":         "compatible",
			"endpoint":         modelSrv.URL + "/v1",
			"model":            "demo-model",
			"allow_compatible": false,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 on test/model when allow_compatible=false, got %d %s", rec.Code, rec.Body.String())
		}

		// Body has allow_compatible: true -> must succeed 204
		rec = postJSON(a, "settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         modelSrv.URL + "/v1",
			"model":            "demo-model",
			"allow_compatible": true,
		})
		if rec.Code != 204 {
			t.Fatalf("expected 204 when both env and body allow compatible, got %d %s", rec.Code, rec.Body.String())
		}

		// Invalid endpoint URL still rejected even when allow_compatible=true
		rec = postJSON(a, "settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         "ftp://127.0.0.1/v1",
			"model":            "demo-model",
			"allow_compatible": true,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 for invalid endpoint, got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing startup ALLOW_COMPATIBLE rejects allow_compatible=true in body", func(t *testing.T) {
		t.Setenv("ALLOW_COMPATIBLE", "")
		a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
		rec := postJSON(a, "settings", map[string]any{
			"provider":         "compatible",
			"endpoint":         modelSrv.URL + "/v1",
			"model":            "demo-model",
			"allow_compatible": true,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 without startup ALLOW_COMPATIBLE=1, got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("ALLOW_REMOTE=1 still rejects allow_remote=false in body", func(t *testing.T) {
		t.Setenv("ALLOW_REMOTE", "1")
		a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
		rec := postJSON(a, "settings", map[string]any{
			"provider":     "ollama",
			"endpoint":     "https://example.org",
			"model":        "demo-model",
			"allow_remote": false,
		})
		if rec.Code != 400 {
			t.Fatalf("expected 400 when body allow_remote=false, got %d %s", rec.Code, rec.Body.String())
		}
		rec = postJSON(a, "settings", map[string]any{
			"provider":     "ollama",
			"endpoint":     "https://example.org",
			"model":        "demo-model",
			"allow_remote": true,
		})
		if rec.Code != 204 {
			t.Fatalf("expected 204 when both env and body allow remote HTTPS, got %d %s", rec.Code, rec.Body.String())
		}
	})
}
