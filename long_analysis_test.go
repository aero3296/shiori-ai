package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestChunkDocumentUnicodeParagraphCodeAndBoundaries(t *testing.T) {
	pol := ChunkPolicy{
		SinglePassMaxRunes: 500,
		TargetChunkRunes:   220,
		MaxChunkRunes:      280,
		OverlapRunes:       50,
		MaxChunks:          30,
	}

	t.Run("short document stays single chunk", func(t *testing.T) {
		body := "这是一篇短文，包含中文、English 与 emoji 🚀。"
		chunks, runes := chunkDocument(body, pol)
		if len(chunks) != 1 || runes != utf8.RuneCountInString(body) || chunks[0].Content != body {
			t.Fatalf("unexpected short chunking: len=%d runes=%d chunks=%+v", len(chunks), runes, chunks)
		}
	})

	t.Run("Unicode combining marks, CJK, emoji, oversized paragraph and fenced code block", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("# 第一节 开头事实\n\n")
		sb.WriteString("HEAD_FACT_ALPHA：文档开头定义核心规则。Cafe\u0301 与 emoji 👩\u200d💻 不应被拆断。")
		// Oversized single paragraph with Chinese & English sentences (> MaxChunkRunes).
		for i := 0; i < 18; i++ {
			fmt.Fprintf(&sb, "第%d句讨论分段算法与 Go 1.19 版本兼容性，并测试 go.dev 链接不误切。", i+1)
		}
		sb.WriteString("\n\n## 第二节 超长代码块\n\n```go\n")
		for i := 0; i < 18; i++ {
			fmt.Fprintf(&sb, "func sampleHelper%02d(v int) int { return v + %d } // MIDDLE_CODE_%02d\n", i, i, i)
		}
		sb.WriteString("```\n\n## 第三节 结尾与无标点长串\n\n")
		sb.WriteString(strings.Repeat("汉e\u0301字", 120)) // unpunctuated combining-mark sequence > MaxChunkRunes
		sb.WriteString("\n\nTAIL_FACT_OMEGA：文档最末尾的嵌套列表与收尾结论必须完整保留。")

		body := sb.String()
		chunks, totalRunes := chunkDocument(body, pol)
		if len(chunks) < 4 {
			t.Fatalf("expected >=4 chunks, got %d", len(chunks))
		}
		if chunks[0].StartRune != 0 || chunks[len(chunks)-1].EndRune != totalRunes {
			t.Fatalf("coverage mismatch: first.Start=%d last.End=%d total=%d", chunks[0].StartRune, chunks[len(chunks)-1].EndRune, totalRunes)
		}
		var sawHead, sawMidCode, sawTail bool
		for i, ch := range chunks {
			if ch.Index != i+1 || ch.Total != len(chunks) {
				t.Fatalf("bad chunk numbering at %d: %+v", i, ch)
			}
			if !utf8.ValidString(ch.Content) || !utf8.ValidString(ch.PrevContext) {
				t.Fatalf("invalid UTF-8 in chunk %d", ch.Index)
			}
			if ch.RuneCount > pol.MaxChunkRunes {
				t.Fatalf("chunk %d exceeded MaxChunkRunes (%d > %d)", ch.Index, ch.RuneCount, pol.MaxChunkRunes)
			}
			if i > 0 {
				if ch.StartRune < chunks[i-1].StartRune {
					t.Fatalf("non-monotonic chunk offsets: %d < %d", ch.StartRune, chunks[i-1].StartRune)
				}
				if ch.PrevContext == "" {
					t.Fatalf("expected non-empty PrevContext on chunk %d", ch.Index)
				}
			}
			// Verify combining mark is never orphaned at start of chunk content.
			firstRune, _ := utf8.DecodeRuneInString(ch.Content)
			if isCombiningOrJoiner(firstRune) {
				t.Fatalf("chunk %d starts with combining/joiner rune %U", ch.Index, firstRune)
			}
			// Oversized fenced code block parts must have balanced opening & closing fences.
			if strings.Contains(ch.Content, "```go") {
				if strings.Count(ch.Content, "```")%2 != 0 {
					t.Fatalf("unbalanced code fence in chunk %d:\n%s", ch.Index, ch.Content)
				}
			}
			if strings.Contains(ch.Content, "HEAD_FACT_ALPHA") {
				sawHead = true
			}
			if strings.Contains(ch.Content, "MIDDLE_CODE_17") {
				sawMidCode = true
			}
			if strings.Contains(ch.Content, "TAIL_FACT_OMEGA") {
				sawTail = true
			}
		}
		if !sawHead || !sawMidCode || !sawTail {
			t.Fatalf("lost facts across chunks: head=%v midCode=%v tail=%v", sawHead, sawMidCode, sawTail)
		}
	})
}

func TestLongDocumentHeadMiddleTailAndHierarchicalReduce(t *testing.T) {
	// Build a ~35,000-rune synthetic long document (modeled after go.dev/doc/comment ~29,019 non-space chars)
	// with distinct unique markers at the head, middle, and very tail (well past the old 12,000-rune cutoff).
	headFact := "UNIQUE_HEAD_PACKAGE_DOC_901"
	midFact := "UNIQUE_MIDDLE_DEPRECATED_DIRECTIVE_902"
	tailFact := "UNIQUE_TAIL_NESTED_LIST_WORKAROUND_903"

	var doc strings.Builder
	doc.WriteString("Packages\n")
	doc.WriteString("首段核心事实：" + headFact + "，每个导出包应具备以 Package 开头的完整句注释。\n")
	for i := 0; i < 230; i++ {
		fmt.Fprintf(&doc, "第 %03d 段开头说明：go doc 与 pkgsite 会按语义换行重新排版段落文本，并保留缩进代码块格式。\n", i+1)
	}
	doc.WriteString("Deprecated\n")
	doc.WriteString("中段核心事实：" + midFact + "，标记废弃符号须使用独立段落以 Deprecated: 开头。\n")
	for i := 0; i < 230; i++ {
		fmt.Fprintf(&doc, "第 %03d 段中段说明：Doc links 使用方括号引用同包或跨包标识符，gofmt 会规范化缩进列表。\n", i+1)
	}
	doc.WriteString("Lists\n")
	for i := 0; i < 190; i++ {
		fmt.Fprintf(&doc, "第 %03d 段结尾说明：代码块通过缩进识别，Go 1.19 gofmt 启发式修复常见排版陷阱。\n", i+1)
	}
	doc.WriteString("结尾核心事实：" + tailFact + "，Go 文档注释不支持嵌套列表，可通过混用有序与无序标记变通。\n")

	longBody := doc.String()
	totalRunes := utf8.RuneCountInString(longBody)
	if totalRunes < 28000 {
		t.Fatalf("expected >=28000 runes test doc, got %d", totalRunes)
	}

	extractTokens := func(s string) []string {
		var found []string
		for _, tok := range []string{headFact, midFact, tailFact} {
			if strings.Contains(s, tok) {
				found = append(found, tok)
			}
		}
		return found
	}

	t.Run("default policy (~35k doc) covers head/middle/tail via DeepSeek-compatible endpoint and caps concurrency", func(t *testing.T) {
		var totalCalls atomic.Int32
		var inFlight atomic.Int32
		var maxInFlight atomic.Int32
		var mu sync.Mutex
		var reduceInput string
		var sawAuthHeader string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			time.Sleep(15 * time.Millisecond)

			totalCalls.Add(1)
			mu.Lock()
			sawAuthHeader = r.Header.Get("Authorization")
			mu.Unlock()

			var req struct {
				Stream         bool                `json:"stream"`
				Messages       []map[string]string `json:"messages"`
				ResponseFormat map[string]string   `json:"response_format"`
			}
			check(t, json.NewDecoder(r.Body).Decode(&req))
			if req.Stream || req.ResponseFormat["type"] != "json_object" {
				t.Errorf("invalid DeepSeek-compatible payload: %+v", req)
			}
			userMsg := req.Messages[len(req.Messages)-1]["content"]
			tokens := extractTokens(userMsg)

			isReduce := strings.Contains(userMsg, "按原始顺序提取")
			if isReduce {
				mu.Lock()
				reduceInput = userMsg
				mu.Unlock()
				res := Analysis{
					Summary:  fmt.Sprintf("全篇汇总涵盖开头(%s)、中段(%s)与结尾(%s)核心规范。", headFact, midFact, tailFact),
					Category: "编程语言",
					Tags:     []string{"Go注释", "文档规范", "长文汇总"},
					Points: []string{
						"开头事实：" + headFact,
						"中段事实：" + midFact,
						"结尾事实：" + tailFact,
					},
				}
				raw, _ := json.Marshal(res)
				send(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(raw)}}}})
				return
			}

			pts := []string{"本段覆盖 Go 文档注释规则"}
			for _, tok := range tokens {
				pts = append(pts, "保留独有事实："+tok)
			}
			summary := "本段提取了 Go 文档注释相关规范。"
			if len(tokens) > 0 {
				summary = "本段包含关键事实：" + strings.Join(tokens, "、") + "。"
			}
			res := Analysis{
				Summary:  summary,
				Category: "编程语言",
				Tags:     []string{"Go注释", "分段提取"},
				Points:   pts,
			}
			raw, _ := json.Marshal(res)
			send(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(raw)}}}})
		}))
		defer srv.Close()

		a := fixture(t, config{
			provider: "compatible",
			endpoint: srv.URL + "/v1",
			model:    "deepseek-chat",
			key:      "sk-synthetic-long-test",
			password: "synthetic-local-test",
		})
		check(t, a.save(Item{ID: 1, Title: "Go Doc Comments", URL: "https://go.dev/doc/comment", Body: longBody}))
		check(t, a.process())

		got, err := a.get(1)
		check(t, err)
		a.attachItemProgress(&got)
		if got.Status != "completed" {
			t.Fatalf("expected completed, got %+v", got)
		}
		for _, tok := range []string{headFact, midFact, tailFact} {
			if !strings.Contains(reduceInput, tok) {
				t.Fatalf("reduce prompt missed token %s", tok)
			}
			if !strings.Contains(got.Summary, tok) {
				t.Fatalf("final summary missed token %s: %s", tok, got.Summary)
			}
		}
		if got.Progress == nil || got.Progress.Mode != "chunked" || got.Progress.TotalChunks < 3 || got.Progress.CallsUsed != int(totalCalls.Load()) {
			t.Fatalf("unexpected progress meta: %+v calls=%d", got.Progress, totalCalls.Load())
		}
		if maxInFlight.Load() > int32(a.policy.MaxConcurrency) {
			t.Fatalf("concurrency exceeded cap: maxInFlight=%d cap=%d", maxInFlight.Load(), a.policy.MaxConcurrency)
		}
		if sawAuthHeader != "Bearer sk-synthetic-long-test" {
			t.Fatalf("unexpected auth header: %q", sawAuthHeader)
		}
		t.Logf("long doc runes=%d chunks=%d calls=%d maxConcurrency=%d", totalRunes, got.Progress.TotalChunks, got.Progress.CallsUsed, maxInFlight.Load())
	})

	t.Run("hierarchical multi-level reduce preserves head/middle/tail when chunks > ReduceBatchSize", func(t *testing.T) {
		var calls atomic.Int32
		var finalPrompt string
		var mu sync.Mutex
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var req struct {
				Messages []map[string]string `json:"messages"`
			}
			check(t, json.NewDecoder(r.Body).Decode(&req))
			userMsg := req.Messages[len(req.Messages)-1]["content"]
			tokens := extractTokens(userMsg)
			isFinal := strings.Contains(userMsg, "覆盖开头、中段与结尾全篇")
			if isFinal {
				mu.Lock()
				finalPrompt = userMsg
				mu.Unlock()
			}
			summary := "阶段汇总：保留关键内容。"
			pts := []string{"阶段通用要点"}
			if len(tokens) > 0 {
				summary = "阶段保留事实：" + strings.Join(tokens, "、")
				pts = nil
				for _, tok := range tokens {
					pts = append(pts, "要点："+tok)
				}
			}
			raw, _ := json.Marshal(Analysis{
				Summary:  summary,
				Category: "技术文档",
				Tags:     []string{"分层汇总", "长文", "测试"},
				Points:   pts,
			})
			send(w, 200, map[string]any{"message": map[string]string{"content": string(raw)}})
		}))
		defer srv.Close()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "qwen3:8b", password: "synthetic-local-test"})
		a.policy = ChunkPolicy{
			SinglePassMaxRunes: 2000,
			TargetChunkRunes:   2800,
			MaxChunkRunes:      3400,
			OverlapRunes:       100,
			MaxChunks:          24,
			MaxTotalCalls:      32,
			MaxConcurrency:     2,
			ReduceBatchSize:    4,
			ReduceMaxRunes:     6000,
			ChunkTimeout:       5 * time.Second,
			TotalTimeout:       30 * time.Second,
			MaxCallRetries:     1,
			RetryBaseDelay:     5 * time.Millisecond,
		}
		check(t, a.save(Item{ID: 2, Title: "Hierarchical Long Doc", URL: "https://example.org/hier", Body: longBody}))
		check(t, a.process())

		got, err := a.get(2)
		check(t, err)
		if got.Status != "completed" || got.Meta == nil || got.Meta.ReduceLevels < 2 {
			t.Fatalf("expected multi-level hierarchical reduce (>=2 levels), got status=%s meta=%+v", got.Status, got.Meta)
		}
		for _, tok := range []string{headFact, midFact, tailFact} {
			if !strings.Contains(finalPrompt, tok) || !strings.Contains(got.Summary, tok) {
				t.Fatalf("hierarchical reduce lost token %s (finalPrompt=%q summary=%q)", tok, finalPrompt, got.Summary)
			}
		}
		t.Logf("hierarchical chunks=%d reduceLevels=%d totalCalls=%d", got.Meta.TotalChunks, got.Meta.ReduceLevels, calls.Load())
	})
}

func TestShortArticleSingleCallAndOfflinePreserved(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"短文单次摘要。","category":"随笔","tags":["短文","单次","测试"],"key_points":["短文要点"]}`}})
	}))
	defer srv.Close()

	a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo", password: "synthetic-local-test"})
	check(t, a.save(Item{ID: 1, Title: "短文", URL: "https://example.org/short", Body: strings.Repeat("这是一篇短文测试。", 200)}))
	check(t, a.process())
	got, err := a.get(1)
	check(t, err)
	if got.Status != "completed" || calls.Load() != 1 || got.Meta == nil || got.Meta.Mode != "single" || got.Meta.TotalChunks != 1 {
		t.Fatalf("expected single call for short article, got calls=%d item=%+v", calls.Load(), got)
	}

	// Offline mode still uses extract() with 0 model calls even for long text.
	b := fixture(t, config{provider: "offline", password: "synthetic-local-test"})
	check(t, b.save(Item{ID: 1, Title: "离线长文", URL: "https://example.org/offline-long", Body: strings.Repeat("离线测试正文句子。", 2500)}))
	check(t, b.process())
	off, err := b.get(1)
	check(t, err)
	if off.Status != "completed" || off.Category != "离线摘录" || off.Summary == "" {
		t.Fatalf("offline mode behavior altered: %+v", off)
	}
}

func TestChunkRetryPartialFailureOverLimitAndPreserveExisting(t *testing.T) {
	longBody := strings.Repeat("这是一个分段测试段落，用于验证局部失败、重试与已有结果保留。\n\n", 180)

	t.Run("transient chunk failure retries and succeeds", func(t *testing.T) {
		var chunk2Fails atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []map[string]string }
			check(t, json.NewDecoder(r.Body).Decode(&req))
			userMsg := req.Messages[len(req.Messages)-1]["content"]
			if strings.Contains(userMsg, "第 2/") && chunk2Fails.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
			send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"重试后成功的中文摘要。","category":"技术","tags":["重试","分段","恢复"],"key_points":["分段重试成功"]}`}})
		}))
		defer srv.Close()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo"})
		a.policy = ChunkPolicy{SinglePassMaxRunes: 500, TargetChunkRunes: 1200, MaxChunkRunes: 1500, MaxChunks: 10, MaxTotalCalls: 20, MaxConcurrency: 2, MaxCallRetries: 2, RetryBaseDelay: 5 * time.Millisecond}
		check(t, a.save(Item{ID: 1, Title: "Retry Test", URL: "https://example.org/retry", Body: longBody}))
		check(t, a.process())
		got, err := a.get(1)
		check(t, err)
		if got.Status != "completed" || chunk2Fails.Load() < 2 {
			t.Fatalf("expected transient retry success, got status=%s fails=%d err=%q", got.Status, chunk2Fails.Load(), got.Error)
		}
	})

	t.Run("persistent chunk failure preserves partial extracted results on new item", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []map[string]string }
			check(t, json.NewDecoder(r.Body).Decode(&req))
			userMsg := req.Messages[len(req.Messages)-1]["content"]
			if strings.Contains(userMsg, "第 3/") {
				w.WriteHeader(500)
				return
			}
			send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"已提取有效分段摘要。","category":"技术","tags":["分段","保留"],"key_points":["保留的有效分段要点"]}`}})
		}))
		defer srv.Close()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo"})
		a.policy = ChunkPolicy{SinglePassMaxRunes: 500, TargetChunkRunes: 1200, MaxChunkRunes: 1500, MaxChunks: 10, MaxTotalCalls: 20, MaxConcurrency: 2, MaxCallRetries: 1, RetryBaseDelay: 5 * time.Millisecond}
		check(t, a.save(Item{ID: 1, Title: "Partial Fail", URL: "https://example.org/partial", Body: longBody}))
		for range 4 {
			_, err := a.db.Exec("UPDATE items SET due=0")
			check(t, err)
			check(t, a.process())
		}
		got, err := a.get(1)
		check(t, err)
		if got.Status != "failed" || !strings.Contains(got.Error, "第 3 段") || !strings.Contains(got.Summary, "已提取有效分段摘要") || got.Meta == nil || !got.Meta.Partial {
			t.Fatalf("expected failed with clear error & preserved partial result, got %+v", got)
		}
	})

	t.Run("over-limit article fails fast with clear hint and preserves prior valid completed result", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(500)
		}))
		defer srv.Close()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo"})
		a.policy = ChunkPolicy{SinglePassMaxRunes: 500, TargetChunkRunes: 800, MaxChunkRunes: 1000, MaxChunks: 3, MaxTotalCalls: 5, MaxConcurrency: 2}
		check(t, a.save(Item{ID: 1, Title: "Over Limit", URL: "https://example.org/over", Body: longBody}))
		// Seed a prior valid result, then re-analyze via retry().
		priorJSON, _ := json.Marshal(Analysis{Summary: "之前已保存的有效中文摘要。", Category: "归档", Tags: []string{"历史", "有效", "结果"}, Points: []string{"旧要点保留"}})
		_, err := a.db.Exec("UPDATE items SET status='completed',result=? WHERE id=1", string(priorJSON))
		check(t, err)

		check(t, a.retry(1))
		check(t, a.process())
		got, err := a.get(1)
		check(t, err)
		if got.Status != "failed" || calls.Load() != 0 {
			t.Fatalf("over-limit should fail fast with 0 calls, got status=%s calls=%d", got.Status, calls.Load())
		}
		if !strings.Contains(got.Error, "超过单篇上限") {
			t.Fatalf("expected clear over-limit message, got %q", got.Error)
		}
		if got.Summary != "之前已保存的有效中文摘要。" || len(got.Points) != 1 {
			t.Fatalf("prior valid result was NOT preserved: %+v", got)
		}
	})
}

func TestCancelRunningLongAnalysisAndLeaseHeartbeat(t *testing.T) {
	t.Run("POST /api/insights/{id}/cancel aborts running long analysis immediately and preserves prior result", func(t *testing.T) {
		longBody := strings.Repeat("取消测试段落内容，用于验证运行中长文分析立即中止。\n\n", 180)
		chunk1Started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			if n == 1 {
				close(chunk1Started)
			}
			select {
			case <-r.Context().Done():
				return
			case <-release:
				send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"不应写入的摘要","category":"测试","tags":["甲","乙","丙"],"key_points":["甲"]}`}})
			}
		}))
		defer func() {
			close(release)
			srv.CloseClientConnections()
			srv.Close()
		}()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo", password: "synthetic-local-test"})
		a.policy = ChunkPolicy{SinglePassMaxRunes: 500, TargetChunkRunes: 1200, MaxChunkRunes: 1500, MaxChunks: 10, MaxTotalCalls: 20, MaxConcurrency: 1, ChunkTimeout: 10 * time.Second, TotalTimeout: 30 * time.Second}
		check(t, a.save(Item{ID: 1, Title: "Cancel Target", URL: "https://example.org/cancel", Body: longBody}))
		priorJSON, _ := json.Marshal(Analysis{Summary: "取消前保留的有效摘要。", Category: "保留", Tags: []string{"一", "二", "三"}, Points: []string{"已有要点"}})
		_, err := a.db.Exec("UPDATE items SET status='completed',result=? WHERE id=1", string(priorJSON))
		check(t, err)
		check(t, a.retry(1))

		done := make(chan error, 1)
		go func() { done <- a.process() }()

		select {
		case <-chunk1Started:
		case <-time.After(3 * time.Second):
			t.Fatal("chunk 1 never started")
		}

		// Live progress should be observable on GET /api/insights/1 while running.
		detailRec := request(t, a, "GET", "insights/1", 200)
		var liveItem Item
		check(t, json.Unmarshal(detailRec.Body.Bytes(), &liveItem))
		if liveItem.Status != "running" || liveItem.Progress == nil || liveItem.Progress.Mode != "chunked" || liveItem.Progress.TotalChunks < 2 {
			t.Fatalf("expected live chunked progress while running, got %+v", liveItem)
		}

		// Cancel via HTTP API.
		cancelRec := request(t, a, "POST", "insights/1/cancel", 200)
		var cancelResp struct {
			Status    string `json:"status"`
			Cancelled bool   `json:"cancelled"`
		}
		check(t, json.Unmarshal(cancelRec.Body.Bytes(), &cancelResp))
		if cancelResp.Status != "cancelled" || !cancelResp.Cancelled {
			t.Fatalf("unexpected cancel response: %+v", cancelResp)
		}

		select {
		case err := <-done:
			check(t, err)
		case <-time.After(3 * time.Second):
			t.Fatal("process did not abort promptly after cancel")
		}

		got, err := a.get(1)
		check(t, err)
		if got.Status != "cancelled" || got.Summary != "取消前保留的有效摘要。" {
			t.Fatalf("expected cancelled with preserved summary, got %+v", got)
		}
		if calls.Load() > 2 {
			t.Fatalf("cancel failed to stop remaining chunks, calls=%d", calls.Load())
		}
	})

	t.Run("lease heartbeat renews running lease so second worker cannot steal long job", func(t *testing.T) {
		longBody := strings.Repeat("租约续期测试段落内容，用于验证长文执行超过初始租约期时不会被重复领取。\n\n", 120)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(650 * time.Millisecond)
			send(w, 200, map[string]any{"message": map[string]string{"content": `{"summary":"租约续期后的中文摘要。","category":"系统","tags":["租约","续期","并发"],"key_points":["租约有效续期"]}`}})
		}))
		defer srv.Close()

		a := fixture(t, config{provider: "ollama", endpoint: srv.URL, model: "demo"})
		a.leaseDuration = 2 * time.Second
		a.leaseRenewInterval = 200 * time.Millisecond
		a.policy = ChunkPolicy{SinglePassMaxRunes: 500, TargetChunkRunes: 1500, MaxChunkRunes: 1800, MaxChunks: 10, MaxTotalCalls: 20, MaxConcurrency: 1, ChunkTimeout: 5 * time.Second, TotalTimeout: 20 * time.Second}
		check(t, a.save(Item{ID: 1, Title: "Lease Long Job", URL: "https://example.org/lease", Body: longBody}))

		done := make(chan error, 1)
		go func() { done <- a.process() }()

		// Wait longer than initial 2s leaseDuration; heartbeat must keep renewing `due`.
		time.Sleep(2250 * time.Millisecond)
		if err := a.process(); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("second worker stole active leased task! err=%v", err)
		}

		select {
		case err := <-done:
			check(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("long lease job timed out")
		}
		got, err := a.get(1)
		check(t, err)
		if got.Status != "completed" || got.Meta == nil || got.Meta.CallsUsed != int(calls.Load()) {
			t.Fatalf("unexpected lease test result: status=%s meta=%+v calls=%d", got.Status, got.Meta, calls.Load())
		}
	})
}
