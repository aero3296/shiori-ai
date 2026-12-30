package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func postJSONReq(t *testing.T, h http.Handler, password, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if s, ok := payload.(string); ok {
		body = []byte(s)
	} else {
		var err error
		body, err = json.Marshal(payload)
		check(t, err)
	}
	req := httptest.NewRequest("POST", "http://"+address+"/api/"+path, bytes.NewReader(body))
	req.Header.Set("X-Shiori-AI", "1")
	req.Header.Set("Content-Type", "application/json")
	if password != "" {
		req.SetBasicAuth("reader", password)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestURLNormalizationAndDeduplication(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"HTTPS://Example.COM:443/doc/comment/?utm_source=rss&utm_medium=email&b=2&a=1#section-1", "https://example.com/doc/comment?a=1&b=2"},
		{"http://EXAMPLE.org:80/", "http://example.org/"},
		{"http://example.org", "http://example.org/"},
		{"https://go.dev/doc/comment/?fbclid=abc&gclid=def&spm=1.2&vd_source=xyz", "https://go.dev/doc/comment"},
		{"https://example.org/Path/Case/", "https://example.org/Path/Case"},
		{"https://example.org/search?q=golang&utm_campaign=test&page=2#top", "https://example.org/search?page=2&q=golang"},
	}
	for _, tc := range cases {
		got, err := normalizeBookmarkURL(tc.in)
		if err != nil {
			t.Fatalf("normalizeBookmarkURL(%q) error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeBookmarkURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()

	// Seed an upstream synced bookmark to verify dedup also catches synced records.
	check(t, a.save(Item{
		ID:    42,
		Title: "上游同步文章",
		URL:   "https://Example.ORG/synced/article/?utm_source=newsletter#intro",
		Body:  "这是来自上游同步的正文内容。",
	}))

	// Local add with equivalent URL must be rejected with 409 and existing item metadata.
	rec := postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url":    "https://example.org:443/synced/article?gclid=123#other",
		"manual": true,
		"title":  "重复标题",
	})
	if rec.Code != 409 {
		t.Fatalf("expected 409 duplicate against synced item, got %d: %s", rec.Code, rec.Body.String())
	}
	var dupResp struct {
		Error     string         `json:"error"`
		Duplicate *duplicateInfo `json:"duplicate"`
	}
	check(t, json.Unmarshal(rec.Body.Bytes(), &dupResp))
	if dupResp.Duplicate == nil || dupResp.Duplicate.ID != 42 || dupResp.Duplicate.Title != "上游同步文章" {
		t.Fatalf("unexpected duplicate payload: %+v", dupResp)
	}

	// First local manual bookmark succeeds.
	rec = postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url":    "https://example.com/guide/?utm_source=share#top",
		"manual": true,
		"title":  "手动收藏指南",
		"body":   "第一段测试正文内容。",
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 on first add, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
	}
	check(t, json.Unmarshal(rec.Body.Bytes(), &created))
	if created.Status != "pending" {
		t.Fatalf("expected pending status when body provided, got %+v", created)
	}

	// Second add with normalized-equivalent URL (auto mode) fails fast with 409 before network fetch.
	rec = postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url": "https://EXAMPLE.COM:443/guide#bottom",
	})
	if rec.Code != 409 {
		t.Fatalf("expected 409 duplicate on auto add, got %d: %s", rec.Code, rec.Body.String())
	}
	dupResp = struct {
		Error     string         `json:"error"`
		Duplicate *duplicateInfo `json:"duplicate"`
	}{}
	check(t, json.Unmarshal(rec.Body.Bytes(), &dupResp))
	if dupResp.Duplicate == nil || dupResp.Duplicate.ID != created.ID || dupResp.Duplicate.Title != "手动收藏指南" {
		t.Fatalf("unexpected local duplicate payload: %+v", dupResp)
	}
}

func TestManualSaveAndBodyEditReanalyze(t *testing.T) {
	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()

	// Manual save still strictly blocks SSRF / private / loopback / credentials / invalid scheme.
	for _, bad := range []string{
		"http://127.0.0.1/secret",
		"http://[::1]/secret",
		"http://localhost/admin",
		"http://192.168.1.10/router",
		"http://10.0.0.1/internal",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"https://" + "u" + ":" + "p@example.com/private",
		"https://example.com:8443/nonstd",
	} {
		rec := postJSONReq(t, h, a.cfg.password, "books", map[string]any{
			"url":    bad,
			"manual": true,
			"title":  "非法地址",
		})
		if rec.Code != 422 {
			t.Fatalf("manual save %q: expected 422, got %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// Reject control characters and >1 MiB body.
	rec := postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url":    "https://example.com/ctrl",
		"manual": true,
		"title":  "控制字符测试",
		"body":   "正常正文\x00含空字节",
	})
	if rec.Code != 400 {
		t.Fatalf("expected 400 for control byte in body, got %d %s", rec.Code, rec.Body.String())
	}

	rec = postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url":    "https://example.com/huge-body",
		"manual": true,
		"title":  "超大正文",
		"body":   strings.Repeat("甲", 400000), // > 1 MiB UTF-8 bytes
	})
	if rec.Code != 400 {
		t.Fatalf("expected 400 for >1 MiB manual body, got %d %s", rec.Code, rec.Body.String())
	}

	// Manual save without body -> waiting_content; blank title falls back to hostname.
	rec = postJSONReq(t, h, a.cfg.password, "books", map[string]any{
		"url":    "https://example.org/waiting-page",
		"manual": true,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 manual save without body, got %d %s", rec.Code, rec.Body.String())
	}
	var res struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
	}
	check(t, json.Unmarshal(rec.Body.Bytes(), &res))
	if res.Status != "waiting_content" {
		t.Fatalf("expected waiting_content, got %+v", res)
	}
	got, err := a.get(res.ID)
	check(t, err)
	if got.Title != "example.org" || got.Status != "waiting_content" || got.Body != "" {
		t.Fatalf("unexpected waiting item: %+v", got)
	}

	// Edit existing item to supply body + trigger reanalyze -> pending -> process -> completed.
	bodyText := "手动补录的第一段中文正文。第二段讨论数据库索引与查询计划。第三段总结离线摘录效果。"
	rec = postJSONReq(t, h, a.cfg.password, fmt.Sprintf("books/%d", res.ID), map[string]any{
		"title":     "补录正文后的文章",
		"category":  "工程笔记",
		"tags":      []string{"手动补录", "索引"},
		"body":      bodyText,
		"reanalyze": true,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 on edit with body, got %d %s", rec.Code, rec.Body.String())
	}
	check(t, a.process())
	got, err = a.get(res.ID)
	check(t, err)
	if got.Status != "completed" || got.Title != "补录正文后的文章" || got.Body != bodyText || got.Summary == "" {
		t.Fatalf("unexpected analyzed item after body supplement: %+v", got)
	}

	// One-click reanalyze without changing body resets completed -> pending.
	rec = postJSONReq(t, h, a.cfg.password, fmt.Sprintf("books/%d", res.ID), map[string]any{
		"title":     "补录正文后的文章",
		"category":  "工程笔记",
		"tags":      []string{"手动补录", "索引"},
		"reanalyze": true,
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 on reanalyze edit, got %d %s", rec.Code, rec.Body.String())
	}
	got, err = a.get(res.ID)
	check(t, err)
	if got.Status != "pending" {
		t.Fatalf("expected pending after reanalyze flag, got %s", got.Status)
	}

	// Clearing body returns item to waiting_content.
	rec = postJSONReq(t, h, a.cfg.password, fmt.Sprintf("books/%d", res.ID), map[string]any{
		"title": "清空正文测试",
		"body":  "",
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 clearing body, got %d %s", rec.Code, rec.Body.String())
	}
	got, err = a.get(res.ID)
	check(t, err)
	if got.Status != "waiting_content" || got.Body != "" {
		t.Fatalf("expected waiting_content after clearing body, got %+v", got)
	}
}

func TestBatchExportMarkdown(t *testing.T) {
	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()

	check(t, a.save(Item{ID: 10, Title: "第一篇 <script>", URL: "https://example.org/10", Body: "第一篇正文内容。\n![img](file:///x)"}))
	check(t, a.save(Item{ID: 11, Title: "第二篇无正文", URL: "https://example.org/11", Body: ""}))
	check(t, a.save(Item{ID: 12, Title: "第三篇正常", URL: "https://example.org/12", Body: "第三篇正文内容。"}))
	check(t, a.process())
	check(t, a.process())

	// Request in reverse order with duplicate ID, empty-body ID, and missing ID.
	rec := postJSONReq(t, h, a.cfg.password, "export/batch", map[string]any{
		"ids": []int{12, 11, 10, 12, 999},
	})
	if rec.Code != 200 {
		t.Fatalf("expected 200 batch export, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Export-Count") != "2" || rec.Header().Get("X-Export-Skipped") != "2" {
		t.Fatalf("unexpected export headers: count=%q skipped=%q", rec.Header().Get("X-Export-Count"), rec.Header().Get("X-Export-Skipped"))
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("unexpected headers: %v", rec.Header())
	}
	md := rec.Body.String()
	idx12 := strings.Index(md, "第三篇正常")
	idx10 := strings.Index(md, "第一篇")
	if idx12 < 0 || idx10 < 0 || idx12 >= idx10 {
		t.Fatalf("expected item 12 before item 10 in batch export:\n%s", md)
	}
	if strings.Contains(md, "<script>") || strings.Contains(md, "![img]") {
		t.Fatalf("unescaped markdown/html in batch export:\n%s", md)
	}
	if !strings.Contains(md, "导出篇数 2") || !strings.Contains(md, "跳过无正文或不存在条目 2") {
		t.Fatalf("missing batch export summary header:\n%s", md)
	}

	// Only waiting_content item -> 422.
	rec = postJSONReq(t, h, a.cfg.password, "export/batch", map[string]any{"ids": []int{11}})
	if rec.Code != 422 {
		t.Fatalf("expected 422 when all items have no body, got %d %s", rec.Code, rec.Body.String())
	}

	// Empty ids -> 400.
	rec = postJSONReq(t, h, a.cfg.password, "export/batch", map[string]any{"ids": []int{}})
	if rec.Code != 400 {
		t.Fatalf("expected 400 for empty ids, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestAuthRateLimitAndOversizedBody(t *testing.T) {
	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()

	// 5 failed BasicAuth attempts -> 401; 6th -> 429 with Retry-After.
	for i := 1; i <= 6; i++ {
		req := httptest.NewRequest("GET", "http://"+address+"/api/stats", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.SetBasicAuth("reader", "wrong-password-123456")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		want := 401
		if i == 6 {
			want = 429
		}
		if rec.Code != want {
			t.Fatalf("attempt %d: got %d, want %d (%s)", i, rec.Code, want, rec.Body.String())
		}
		if i == 6 && rec.Header().Get("Retry-After") == "" {
			t.Fatal("expected Retry-After header on 429")
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("missing X-Frame-Options header: %v", rec.Header())
		}
	}

	// Another client IP with valid auth succeeds and resets its own counter.
	req := httptest.NewRequest("GET", "http://"+address+"/api/stats", nil)
	req.RemoteAddr = "127.0.0.2:54322"
	req.SetBasicAuth("reader", a.cfg.password)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("expected 200 from unblocked IP, got %d", rec.Code)
	}

	// Oversized request body (>64 KiB) to /api/actions -> 413.
	bigJSON := `{"action":"createFolder","name":"` + strings.Repeat("a", 70000) + `"}`
	req = httptest.NewRequest("POST", "http://"+address+"/api/actions", strings.NewReader(bigJSON))
	req.RemoteAddr = "127.0.0.2:54322"
	req.Header.Set("X-Shiori-AI", "1")
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("reader", a.cfg.password)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("expected 413 for oversized /api/actions body, got %d %s", rec.Code, rec.Body.String())
	}

	// Oversized request body (>2 MiB) to /api/books -> 413.
	hugeBook := `{"url":"https://example.org/x","manual":true,"body":"` + strings.Repeat("b", (2<<20)+1024) + `"}`
	req = httptest.NewRequest("POST", "http://"+address+"/api/books", strings.NewReader(hugeBook))
	req.RemoteAddr = "127.0.0.2:54322"
	req.Header.Set("X-Shiori-AI", "1")
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("reader", a.cfg.password)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("expected 413 for oversized /api/books body, got %d %s", rec.Code, rec.Body.String())
	}

	// Non-GET/HEAD without X-Shiori-AI header -> 403.
	req = httptest.NewRequest("DELETE", "http://"+address+"/api/books", nil)
	req.RemoteAddr = "127.0.0.2:54322"
	req.SetBasicAuth("reader", a.cfg.password)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for DELETE without X-Shiori-AI, got %d", rec.Code)
	}
}

func TestV01ToV03AutoMigration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v01.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	check(t, err)
	_, err = rawDB.Exec(`
PRAGMA user_version=0;
CREATE TABLE meta(id INTEGER PRIMARY KEY, source TEXT, last_sync_at TEXT DEFAULT '',last_sync_error TEXT DEFAULT '');
CREATE TABLE items(
 id INTEGER PRIMARY KEY,title TEXT NOT NULL,url TEXT NOT NULL,body TEXT NOT NULL,
 fingerprint TEXT NOT NULL,generation TEXT NOT NULL,status TEXT NOT NULL,
 result TEXT NOT NULL DEFAULT '{}',error TEXT NOT NULL DEFAULT '',attempt INTEGER DEFAULT 0,due INTEGER DEFAULT 0);
INSERT INTO meta(id,source,last_sync_at) VALUES(1,'','2026-01-01T00:00:00Z');
INSERT INTO items(id,title,url,body,fingerprint,generation,status,result) VALUES
 (1,'旧版已完成','https://Example.ORG:443/v01/doc/?utm_source=old#sec','旧版正文一','fp1','g1','completed','{"summary":"旧版摘要","tags":["旧标签","迁移","测试"],"category":"归档","key_points":["保留要点"]}'),
 (2,'旧版待分析','https://example.org/v01/pending','旧版正文二','fp2','g2','pending','{}'),
 (3,'旧版等待正文','https://example.org/v01/wait','','fp3','g3','waiting_content','{}');
`)
	check(t, err)
	check(t, rawDB.Close())

	a, err := open(context.Background(), config{provider: "offline", password: "synthetic-local-test", path: dbPath})
	check(t, err)
	defer a.close()

	var version int
	check(t, a.db.QueryRow("PRAGMA user_version").Scan(&version))
	if version != 2 {
		t.Fatalf("expected user_version=2 after migration, got %d", version)
	}
	var journalMode string
	check(t, a.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode))
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q", journalMode)
	}
	var fk int
	check(t, a.db.QueryRow("PRAGMA foreign_keys").Scan(&fk))
	if fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", fk)
	}

	// Verify all 3 V0.1 records survived losslessly.
	got1, err := a.get(1)
	check(t, err)
	if got1.Title != "旧版已完成" || got1.Summary != "旧版摘要" || got1.Category != "归档" || len(got1.Tags) != 3 {
		t.Fatalf("unexpected migrated item 1: %+v", got1)
	}
	var canon string
	check(t, a.db.QueryRow("SELECT canonical_url FROM items WHERE id=1").Scan(&canon))
	if canon != "https://example.org/v01/doc" {
		t.Fatalf("expected backfilled canonical_url, got %q", canon)
	}

	// Verify dedup catches migrated V0.1 URL!
	rec := postJSONReq(t, a.routes(), a.cfg.password, "books", map[string]any{
		"url":    "https://example.org/v01/doc/",
		"manual": true,
		"title":  "重复旧文",
	})
	if rec.Code != 409 {
		t.Fatalf("expected 409 against migrated V0.1 item, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestGracefulShutdownLeaseRecovery(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	unblock := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		unblock()
		srv.CloseClientConnections()
		srv.Close()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	a, err := open(ctx, config{
		provider: "ollama",
		endpoint: srv.URL,
		model:    "demo",
		password: "synthetic-local-test",
		path:     filepath.Join(t.TempDir(), "shutdown.db"),
	})
	check(t, err)
	defer a.close()

	check(t, a.save(Item{ID: 1, Title: "停机测试", URL: "https://example.org/shutdown", Body: "一段用于停机租约回收的正文"}))
	done := make(chan error, 1)
	go func() { done <- a.process() }()
	<-started
	cancel()

	select {
	case err := <-done:
		check(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit promptly after context cancel")
	}

	var status string
	var attempt int
	check(t, a.db.QueryRow("SELECT status,attempt FROM items WHERE id=1").Scan(&status, &attempt))
	if status != "pending" || attempt != 0 {
		t.Fatalf("expected lease restored to pending/attempt=0, got status=%s attempt=%d", status, attempt)
	}
}

func TestSearchPerformance500Items(t *testing.T) {
	a := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	h := a.routes()

	categories := []string{"后端架构", "前端工程", "数据库", "分布式系统", "阅读笔记", "安全审计", "设计排版", "效率工具"}
	tagsPool := []string{"Go语言", "SQLite", "性能优化", "Vue3", "并发", "索引", "缓存", "微服务", "安全", "架构", "排版", "搜索", "网络", "运维", "测试"}
	keywords := []string{"分布式缓存", "SQLite WAL", "Happy Eyeballs", "Go协程调度", "前端无障碍", "索引优化", "限流熔断", "知识图谱"}

	tx, err := a.db.Begin()
	check(t, err)
	for f := 1; f <= 5; f++ {
		_, err = tx.Exec("INSERT INTO folders(id,name,parent) VALUES(?,?,NULL)", f, fmt.Sprintf("目录-%d", f))
		check(t, err)
	}
	now := time.Now().Unix()
	for id := 1; id <= 500; id++ {
		cat := categories[id%len(categories)]
		tag1 := tagsPool[id%len(tagsPool)]
		tag2 := tagsPool[(id*3+1)%len(tagsPool)]
		tag3 := tagsPool[(id*7+2)%len(tagsPool)]
		kw := keywords[id%len(keywords)]
		status := "completed"
		if id%25 == 0 {
			status = "failed"
		} else if id%20 == 0 {
			status = "waiting_content"
		}
		body := ""
		if status != "waiting_content" {
			body = fmt.Sprintf("第 %d 篇中英混合测试文档，核心主题为 %s，讨论 latency profiling throughput 与高并发设计模式。", id, kw) + strings.Repeat("这是用于构建五百条书库检索基准的合成中文与 English 技术段落内容。", 15)
		}
		resJSON, _ := json.Marshal(Analysis{
			Summary:  fmt.Sprintf("关于 %s 的第 %d 篇结构化中文摘要。", kw, id),
			Category: cat,
			Tags:     []string{tag1, tag2, tag3},
			Points:   []string{"核心要点一：" + kw, "核心要点二：查询索引与并发安全"},
		})
		rawURL := fmt.Sprintf("https://bench.example.org/articles/%d", id)
		folderID := (id % 5) + 1
		_, err = tx.Exec(
			"INSERT INTO items(id,title,url,canonical_url,body,fingerprint,generation,status,result,folder,local,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,1,?)",
			id, fmt.Sprintf("基准测试文章 %03d · %s", id, kw), rawURL, rawURL, body, fmt.Sprintf("fp-%d", id), "g1", status, string(resJSON), folderID, now-int64(id),
		)
		check(t, err)
	}
	check(t, tx.Commit())

	queries := []struct {
		name  string
		query string
	}{
		{"all_page1", "page=1&limit=20"},
		{"status_folder_tag", "status=completed&folder=2&tag=" + url.QueryEscape("SQLite") + "&page=1&limit=20"},
		{"zh_keyword", "q=" + url.QueryEscape("分布式缓存") + "&page=1&limit=20"},
		{"mixed_zh_en", "q=" + url.QueryEscape("SQLite latency 高并发") + "&page=1&limit=20"},
		{"category_and_q", "category=" + url.QueryEscape("数据库") + "&q=" + url.QueryEscape("索引") + "&page=1&limit=20"},
	}

	for _, tc := range queries {
		var totalDur time.Duration
		var maxDur time.Duration
		const runs = 5
		var lastTotal int
		for range runs {
			start := time.Now()
			req := httptest.NewRequest("GET", "http://"+address+"/api/search?"+tc.query, nil)
			req.SetBasicAuth("reader", a.cfg.password)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			elapsed := time.Since(start)
			if rec.Code != 200 {
				t.Fatalf("%s: status %d %s", tc.name, rec.Code, rec.Body.String())
			}
			var out struct {
				Items []Item `json:"items"`
				Total int    `json:"total"`
			}
			check(t, json.Unmarshal(rec.Body.Bytes(), &out))
			lastTotal = out.Total
			totalDur += elapsed
			if elapsed > maxDur {
				maxDur = elapsed
			}
		}
		avg := totalDur / runs
		t.Logf("BENCH 500-items [%s]: total=%d avg=%v max=%v", tc.name, lastTotal, avg, maxDur)
		if avg > 1000*time.Millisecond {
			t.Fatalf("search %s too slow: avg=%v", tc.name, avg)
		}
	}
}
