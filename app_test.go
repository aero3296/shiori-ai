package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, c config) *app {
	t.Helper()
	if c.path == "" {
		c.path = filepath.Join(t.TempDir(), "fixture.db")
	}
	a, err := open(context.Background(), c)
	check(t, err)
	t.Cleanup(func() { a.wg.Wait(); a.db.Close() })
	return a
}
func request(t *testing.T, a *app, method, path string, code int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://"+address+"/api/"+path, nil)
	req.Header.Set("X-Shiori-AI", "1")
	if a.cfg.password != "" {
		req.SetBasicAuth("reader", a.cfg.password)
	}
	res := httptest.NewRecorder()
	a.routes().ServeHTTP(res, req)
	if res.Code != code {
		t.Fatalf("%s: %d %s", path, res.Code, res.Body.String())
	}
	return res
}
func TestSyncPagesAndDeletion(t *testing.T) {
	var mode atomic.Int32
	var calls atomic.Int32
	gate := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("invalid source request")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/bookmarks":
			calls.Add(1)
			switch mode.Load() {
			case 1:
				w.WriteHeader(500)
				fmt.Fprint(w, "private message")
				return
			case 2, 3, 5:
				fmt.Fprint(w, `{"Items":[],"Total":0}`)
				return
			case 4:
				fmt.Fprint(w, `{"Items":[],"Total":101}`)
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if page == 1 {
				<-gate
			}
			ids := []Item{}
			for id := (page-1)*100 + 1; id <= min(page*100, 101); id++ {
				ids = append(ids, Item{ID: id, Title: "合成", URL: fmt.Sprintf("https://example.org/%d", id)})
			}
			send(w, 200, map[string]any{"Items": ids, "Total": 101})
		default:
			if strings.HasSuffix(r.URL.Path, "/readable") {
				fmt.Fprint(w, `{"Content":"城市花园","HTML":"ignored"}`)
				return
			}
			if mode.Load() == 2 {
				w.WriteHeader(503)
				return
			}
			if mode.Load() == 5 {
				http.NotFound(w, r)
				return
			}
			send(w, 404, map[string]string{"Error": "Bookmark not found"})
		}
	}))
	defer s.Close()
	a := fixture(t, config{source: s.URL, token: "synthetic"})
	request(t, a, "POST", "sync", 202)
	request(t, a, "POST", "sync", 202)
	close(gate)
	a.wg.Wait()
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	for _, m := range []int32{1, 2, 4, 5, 3} {
		mode.Store(m)
		request(t, a, "POST", "sync", 202)
		a.wg.Wait()
		var stat struct {
			Total, Pending int
			Err            string `json:"last_sync_error"`
		}
		check(t, json.Unmarshal(request(t, a, "GET", "stats", 200).Body.Bytes(), &stat))
		if m == 3 {
			if stat.Total != 0 || stat.Err != "" {
				t.Fatal(stat)
			}
			request(t, a, "GET", "insights/1", 404)
		} else if stat.Total != 101 || stat.Pending != 101 || stat.Err == "" || strings.Contains(stat.Err, "private") {
			t.Fatal(stat)
		}
	}
}
func TestQueueGenerationAndRecovery(t *testing.T) {
	var count atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/chat" {
			t.Error("wrong model path")
		}
		n := count.Add(1)
		if n == 1 {
			close(started)
			<-gate
		}
		if n >= 3 {
			w.WriteHeader(429)
			return
		}
		send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"中文摘要","tags":["一","二","三"],"category":"观察","key_points":["要点"]}`}})
	}))
	defer s.Close()
	a := fixture(t, config{provider: "ollama", endpoint: s.URL})
	i := Item{ID: 1, Body: "旧版", URL: "https://example.org"}
	check(t, a.save(i))
	done := make(chan error, 1)
	go func() { done <- a.process() }()
	<-started
	request(t, a, "POST", "insights/1/analyze", 202)
	request(t, a, "POST", "insights/1/analyze", 202)
	check(t, a.save(i))
	if !errors.Is(a.process(), sql.ErrNoRows) {
		t.Error("duplicate job")
	}
	i.Body = "新版"
	check(t, a.save(i))
	close(gate)
	check(t, <-done)
	got, err := a.get(1)
	check(t, err)
	if got.Status != "pending" || got.Summary != "" {
		t.Fatal(got)
	}
	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			if e := a.process(); e != nil && !errors.Is(e, sql.ErrNoRows) {
				t.Error(e)
			}
		})
	}
	group.Wait()
	got, err = a.get(1)
	check(t, err)
	if got.Status != "completed" || count.Load() != 2 {
		t.Fatal(got)
	}
	check(t, a.save(i))
	check(t, a.retry(1))
	for range 4 {
		_, err = a.db.Exec("UPDATE items SET due=0")
		check(t, err)
		check(t, a.process())
	}
	got, err = a.get(1)
	check(t, err)
	if got.Status != "failed" || count.Load() != 6 {
		t.Fatal(got)
	}
	_, err = a.db.Exec("UPDATE items SET status='running'")
	check(t, err)
	check(t, a.db.Close())
	b := fixture(t, a.cfg)
	got, err = b.get(1)
	check(t, err)
	if got.Status != "pending" {
		t.Fatal(got)
	}
}
func TestExportAndBoundary(t *testing.T) {
	a := fixture(t, config{})
	check(t, a.save(Item{ID: 1}))
	request(t, a, "GET", "export/1.md", 422)
	check(t, a.save(Item{ID: 1, Title: "../\r\n# <img>", Body: "![x](file:///x)\n<script>alert(1)</script>"}))
	r := request(t, a, "GET", "export/1.md", 200)
	if strings.Contains(r.Body.String(), "<script>") || strings.Contains(r.Body.String(), "![") || !strings.Contains(r.Header().Get("Content-Disposition"), "filename*=") {
		t.Fatal(r)
	}
	request(t, a, "GET", "search?limit=101", 400)
	request(t, a, "GET", "search?page=2", 200)
	for _, v := range []string{"site", "host", "origin", "header", "auth"} {
		req := httptest.NewRequest("POST", "http://"+address+"/api/sync", nil)
		req.Header.Set("X-Shiori-AI", "1")
		want := 403
		switch v {
		case "site":
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		case "origin":
			req.Header.Set("Origin", "https://example.org")
		case "host":
			req.Host = "example.org"
		case "header":
			req.Header.Del("X-Shiori-AI")
		case "auth":
			a.cfg.password = "synthetic"
			want = 401
		}
		rec := httptest.NewRecorder()
		a.routes().ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatal(v, rec.Code)
		}
	}
}
func TestCompatibleAndOptIn(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("incorrect API")
		}
		send(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"summary":"测试","tags":["标签一","标签二","标签三"],"category":"技术","key_points":["甲"]}`}}}})
	}))
	defer s.Close()
	env := map[string]string{"SHIORI_URL": s.URL, "AI_PROVIDER": "compatible", "AI_BASE_URL": s.URL + "/v1", "APP_PASSWORD": "synthetic-local-test", "SHIORI_TOKEN": "synthetic", "AI_MODEL": "example", "AI_API_KEY": "fixture"}
	f := func(k string) string { return env[k] }
	if _, err := configFrom(f); err == nil {
		t.Fatal("implicit compatible")
	}
	env["ALLOW_COMPATIBLE"] = "1"
	c, err := configFrom(f)
	check(t, err)
	c.path = ""
	a := fixture(t, c)
	_, err = a.analyze(context.Background(), "合成")
	check(t, err)
	env["AI_BASE_URL"] = "https://example.org"
	if _, err = configFrom(f); err == nil {
		t.Fatal("implicit remote")
	}
}
