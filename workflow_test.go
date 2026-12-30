package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// Adapted from AGY's GenerateAcceptanceDataset and CheckExport contracts.
func TestFiftySyntheticPages(t *testing.T) {
	terms := []string{"调度", "缓存", "分布式", "消息队列", "熔断", "流量控制", "知识图谱", "阅读笔记", "模型部署", "向量检索", "indexing", "latency", "profiling", "scheduler", "pipeline", "Go协程", "数据库SQL", "HTTP协议", "Vue组件", "磁盘IO"}
	docs := map[int]string{}
	want := map[string][]int{}
	for n, q := range terms {
		first := 2*n + 1
		if n >= 10 && n < 15 {
			first = 21 + 2*(n-10)
		}
		if n >= 15 {
			first = 31 + 2*(n-15)
		}
		for _, id := range []int{first, first + 1} {
			prefix := "合成文章谈"
			if id > 20 && id <= 30 {
				prefix = "Example of "
			}
			if id > 30 {
				prefix = "Go 技术笔记 "
			}
			docs[id] = prefix + q
			want[q] = append(want[q], id)
		}
	}
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bookmarks":
			rows := []Item{}
			for id := 1; id <= 50; id++ {
				rows = append(rows, Item{ID: id, Title: fmt.Sprintf("样例 %d", id), URL: fmt.Sprintf("https://example.org/doc/%d", id)})
			}
			send(w, 200, map[string]any{"Items": rows, "Total": 50})
		case "/api/chat":
			calls.Add(1)
			raw, _ := json.Marshal(Analysis{Summary: "测试摘要", Tags: []string{"中文", "样例", "阅读"}, Category: "测试", Points: []string{"测试要点"}})
			send(w, 200, map[string]any{"message": map[string]string{"content": string(raw)}})
		default:
			var id int
			if _, err := fmt.Sscanf(r.URL.Path, "/api/v1/bookmarks/%d/readable", &id); err != nil {
				t.Error(err)
			}
			if id > 45 {
				w.WriteHeader(503)
				return
			}
			send(w, 200, map[string]string{"Content": docs[id]})
		}
	}))
	defer mock.Close()
	a := fixture(t, config{provider: "ollama", source: mock.URL, endpoint: mock.URL, password: "synthetic-local-test"})
	check(t, a.save(Item{ID: 999, Title: "保护样本"}))
	syncNow := func() { request(t, a, "POST", "sync", 202); a.wg.Wait() }
	syncNow()
	for range 40 {
		check(t, a.process())
	}
	syncNow()
	var stats struct {
		Total, Completed, Pending int
		Waiting                   int    `json:"waiting_content"`
		Err                       string `json:"last_sync_error"`
	}
	check(t, json.Unmarshal(request(t, a, "GET", "stats", 200).Body.Bytes(), &stats))
	if stats.Total != 46 || stats.Completed != 40 || stats.Waiting != 6 || stats.Pending != 0 || stats.Err == "" || calls.Load() != 40 {
		t.Fatal(stats)
	}
	request(t, a, "GET", "insights/999", 200)
	for _, q := range terms {
		var r struct {
			Items []Item
			Total int
		}
		check(t, json.Unmarshal(request(t, a, "GET", "search?q="+url.QueryEscape(q), 200).Body.Bytes(), &r))
		ids := []int{}
		for _, i := range r.Items {
			ids = append(ids, i.ID)
		}
		slices.Sort(ids)
		if r.Total != 2 || !slices.Equal(ids, want[q]) {
			t.Fatal(q, ids)
		}
	}
	for id := 1; id <= 50; id++ {
		code := 200
		if id > 40 {
			code = 422
		}
		if id > 45 {
			code = 404
		}
		res := request(t, a, "GET", fmt.Sprintf("export/%d.md", id), code)
		if code != 200 {
			assertJSONError(t, res)
			continue
		}
		typ, attrs, err := mime.ParseMediaType(res.Header().Get("Content-Disposition"))
		check(t, err)
		if typ != "attachment" || attrs["filename"] != fmt.Sprintf("收藏-%d.md", id) || res.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || !utf8.Valid(res.Body.Bytes()) || !strings.Contains(res.Body.String(), "测试摘要") || !strings.Contains(res.Body.String(), docs[id]) {
			t.Fatal(id)
		}
	}
	_, err := a.db.Exec("DELETE FROM items WHERE id=1")
	check(t, err)
	assertJSONError(t, request(t, a, "GET", "export/1.md", 404))
	t.Log("20/20 exact sets; 40 exports, 5 missing content, 5 upstream failures; sentinel retained")
}
func assertJSONError(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var x struct{ Error string }
	check(t, json.Unmarshal(w.Body.Bytes(), &x))
	if x.Error == "" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal(w)
	}
}

// AGY CheckAnalyzeDedup, counting actual requests received by a blocked model.
func TestAnalyzeDedup(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		case <-time.After(8 * time.Second):
			w.WriteHeader(504)
			return
		}
		send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"合成摘要","category":"技术","tags":["一","二","三"],"key_points":["要点"]}`}})
	}))
	defer model.Close()
	a := fixture(t, config{password: "synthetic-local-test", provider: "ollama", endpoint: model.URL})
	check(t, a.save(Item{ID: 1, Body: "中文"}))
	_, err := a.db.Exec("UPDATE items SET status='failed'")
	check(t, err)
	start := make(chan struct{})
	codes := make(chan int, 8)
	var wg sync.WaitGroup
	defer func() { unblock(); wg.Wait() }()
	h := a.routes()
	for range 8 {
		wg.Go(func() {
			req := httptest.NewRequest("POST", "http://"+address+"/api/insights/1/analyze", nil)
			req.Header.Set("X-Shiori-AI", "1")
			req.SetBasicAuth("reader", a.cfg.password)
			rec := httptest.NewRecorder()
			<-start
			h.ServeHTTP(rec, req)
			codes <- rec.Code
		})
	}
	close(start)
	deadline := time.After(5 * time.Second)
	for range 8 {
		select {
		case code := <-codes:
			if code != 202 {
				t.Fatal(code)
			}
		case <-deadline:
			t.Fatal("POST timeout")
		}
	}
	done := make(chan error, 1)
	wg.Go(func() { done <- a.process() })
	select {
	case <-started:
	case <-deadline:
		t.Fatal("model timeout")
	}
	if !errors.Is(a.process(), sql.ErrNoRows) {
		t.Fatal("second claim")
	}
	request(t, a, "POST", "insights/1/analyze", 202)
	unblock()
	select {
	case e := <-done:
		check(t, e)
	case <-deadline:
		t.Fatal("completion timeout")
	}
	i, e := a.get(1)
	check(t, e)
	if i.Status != "completed" || !errors.Is(a.process(), sql.ErrNoRows) || calls.Load() != 1 {
		t.Fatal(i, calls.Load())
	}
	t.Log("8 concurrent POST + 1 while running, 1 model request")
}
func TestLeaseAndEndpointChange(t *testing.T) {
	a := fixture(t, config{provider: "demo"})
	check(t, a.seed())
	_, err := a.db.Exec("UPDATE items SET status='running',due=0 WHERE id=1")
	check(t, err)
	check(t, a.process())
	i, err := a.get(1)
	check(t, err)
	if i.Status != "completed" {
		t.Fatal(i)
	}
	check(t, a.db.Close())
	c := a.cfg
	c.endpoint = "http://127.0.0.1:11434"
	b := fixture(t, c)
	i, err = b.get(2)
	check(t, err)
	if i.Status != "cancelled" {
		t.Fatal(i)
	}
	check(t, b.seed())
	i, err = b.get(2)
	check(t, err)
	if i.Status != "pending" {
		t.Fatal(i)
	}
}
