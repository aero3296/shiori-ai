package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

// AGY's eight-record contract, adapted to the package-local SQLite and HTTP handlers.
func TestSearchContract(t *testing.T) {
	type record struct{ title, body, summary, tag, point, state string }
	data := []record{
		{"高并发服务", "服务设计", "多路复用", "服务", "令牌桶", "completed"},
		{"Go语言与SQLite FTS5全文检索入门", "技术资料", "中文搜索", "检索", "双字切分", "completed"},
		{"环境准备", "主机", "监控", "运维基建", "容量", "completed"},
		{"模型推理", "显卡", "显存抖动", "推理", "显存", "completed"},
		{"压测", "高并发", "", "", "", "failed"},
		{"未提取", "", "", "", "", "waiting_content"},
		{"分析中", "运行中", "", "", "", "running"},
		{"队列", "高并发", "", "", "", "pending"},
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) != 2 {
			t.Error("invalid model input")
			w.WriteHeader(400)
			return
		}
		for _, d := range data[:4] {
			if d.body != in.Messages[1].Content {
				continue
			}
			raw, _ := json.Marshal(Analysis{Summary: d.summary, Category: "资料", Tags: []string{d.tag, "中文", "学习"}, Points: []string{d.point}})
			send(w, 200, map[string]any{"message": map[string]string{"content": string(raw)}})
			return
		}
		w.WriteHeader(500)
	}))
	defer model.Close()
	a := fixture(t, config{provider: "ollama", endpoint: model.URL, password: "synthetic-local-test"})
	for n, d := range data {
		id := 101 + n
		check(t, a.save(Item{ID: id, Title: d.title, Body: d.body, URL: fmt.Sprintf("https://example.org/%d", id)}))
		if n < 4 {
			check(t, a.process())
		} else if d.state == "failed" || d.state == "running" {
			_, err := a.db.Exec("UPDATE items SET status=? WHERE id=?", d.state, id)
			check(t, err)
		}
		got, err := a.get(id)
		check(t, err)
		if got.Status != d.state {
			t.Fatal(id, got.Status)
		}
	}
	handler := a.routes()
	for _, tc := range []struct {
		q, status string
		limit     int
		want      []int
	}{
		{"", "", 3, []int{101, 102, 103, 104, 105, 106, 107, 108}},
		{"", "completed", 2, []int{101, 102, 103, 104}},
		{"高并发", "", 2, []int{101, 105, 108}}, {"高并发", "failed", 2, []int{105}},
		{"并发服务", "", 2, []int{101}}, {"多路复用", "", 2, []int{101}}, {"令牌桶", "", 2, []int{101}},
		{"Go语言", "", 2, []int{102}}, {"SQLite FTS5", "", 2, []int{102}}, {"FTS5全文", "", 2, []int{102}},
		{"双字切分", "", 2, []int{102}}, {"运维基建", "", 2, []int{103}}, {"显存抖动", "", 2, []int{104}},
		{"不会命中", "", 2, []int{}},
	} {
		t.Run(tc.q+"-"+tc.status, func(t *testing.T) {
			var ids []int
			for page := 1; page <= (len(tc.want)+tc.limit-1)/tc.limit+1; page++ {
				req := httptest.NewRequest("GET", fmt.Sprintf("http://%s/api/search?q=%s&status=%s&limit=%d&page=%d", address, url.QueryEscape(tc.q), tc.status, tc.limit, page), nil)
				req.SetBasicAuth("reader", a.cfg.password)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				var res struct {
					Items []Item
					Total *int
				}
				check(t, json.Unmarshal(w.Body.Bytes(), &res))
				if w.Code != 200 || res.Items == nil || res.Total == nil || *res.Total != len(tc.want) || len(res.Items) != min(tc.limit, len(tc.want)-len(ids)) {
					t.Fatal(page, w.Body.String())
				}
				for _, item := range res.Items {
					ids = append(ids, item.ID)
				}
			}
			slices.Sort(ids)
			if !slices.Equal(ids, tc.want) {
				t.Fatal(ids)
			}
		})
	}
}
