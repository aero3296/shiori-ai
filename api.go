package main

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type authLimiter struct {
	mu     sync.Mutex
	fails  map[string][]time.Time
	window time.Duration
	limit  int
}

func newAuthLimiter() *authLimiter {
	return &authLimiter{
		fails:  make(map[string][]time.Time),
		window: 60 * time.Second,
		limit:  5,
	}
}

func clientIPFromRequest(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "local"
}

func (l *authLimiter) allow(ip string, now time.Time) (bool, int) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	list := l.fails[ip]
	keep := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	if len(keep) == 0 {
		delete(l.fails, ip)
		return true, 0
	}
	l.fails[ip] = keep
	if len(keep) >= l.limit {
		retryAfter := int(keep[0].Add(l.window).Sub(now).Seconds()) + 1
		if retryAfter < 1 {
			retryAfter = 1
		}
		return false, retryAfter
	}
	return true, 0
}

func (l *authLimiter) recordFailure(ip string, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	if len(l.fails) > 128 {
		for k, v := range l.fails {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.fails, k)
			}
		}
	}
	list := l.fails[ip]
	keep := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	l.fails[ip] = append(keep, now)
}

func (l *authLimiter) reset(ip string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.fails, ip)
	l.mu.Unlock()
}

func send(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	send(w, code, map[string]string{"error": msg})
}
func dbError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "没有这条收藏")
		return
	}
	fail(w, 500, "读取收藏失败")
}
func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	a.gate.RLock()
	password := a.cfg.password
	a.gate.RUnlock()
	mux.HandleFunc("GET /api/settings", a.settings)
	mux.HandleFunc("POST /api/settings", a.settings)
	mux.HandleFunc("POST /api/test/{target}", a.settings)
	mux.HandleFunc("GET /api/catalog", a.catalog)
	mux.HandleFunc("POST /api/books", a.book)
	mux.HandleFunc("POST /api/books/{id}", a.book)
	mux.HandleFunc("POST /api/actions", a.actions)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/stats", a.stats)
	mux.HandleFunc("POST /api/sync", func(w http.ResponseWriter, r *http.Request) { a.syncNow(); w.WriteHeader(202) })
	mux.HandleFunc("GET /api/insights/{id}", a.detail)
	mux.HandleFunc("POST /api/insights/{id}/analyze", a.detail)
	mux.HandleFunc("POST /api/insights/{id}/cancel", a.cancelInsight)
	mux.HandleFunc("POST /api/export/batch", a.exportBatch)
	mux.HandleFunc("GET /api/export/{id}", a.detail)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "接口不存在") })
	webDir := strings.TrimSpace(a.webDir)
	if webDir == "" {
		webDir = "web/dist"
	}
	mux.Handle("/", http.FileServer(http.Dir(webDir)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'none'")
		origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		unsafeMethod := r.Method != "GET" && r.Method != "HEAD"
		if r.Host != address || (origin != "" && origin != "http://"+address) || (site != "" && site != "same-origin" && site != "none") || (unsafeMethod && r.Header.Get("X-Shiori-AI") != "1") {
			fail(w, 403, "访问被拒绝")
			return
		}
		if password != "" {
			ip := clientIPFromRequest(r)
			now := time.Now()
			if ok, retryAfter := a.authLim.allow(ip, now); !ok {
				h.Set("Retry-After", strconv.Itoa(retryAfter))
				fail(w, 429, "登录失败次数过多，请稍后再试")
				return
			}
			user, pass, ok := r.BasicAuth()
			if !ok || user != "reader" || subtle.ConstantTimeCompare([]byte(pass), []byte(password)) != 1 {
				a.authLim.recordFailure(ip, now)
				h.Set("WWW-Authenticate", `Basic realm="Shiori AI", charset="UTF-8"`)
				fail(w, 401, "请登录")
				return
			}
			a.authLim.reset(ip)
		}
		mux.ServeHTTP(w, r)
	})
}
func (a *app) detail(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("id")
	export := strings.HasPrefix(r.URL.Path, "/api/export/")
	if export && !strings.HasSuffix(raw, ".md") {
		fail(w, 404, "文件不存在")
		return
	}
	if export {
		raw = strings.TrimSuffix(raw, ".md")
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		fail(w, 400, "无效编号")
		return
	}
	if r.Method == "POST" {
		if err = a.retry(id); err != nil {
			dbError(w, err)
			return
		}
		w.WriteHeader(202)
		return
	}
	i, err := a.get(id)
	if err != nil {
		dbError(w, err)
		return
	}
	if !export {
		a.attachItemProgress(&i)
		send(w, 200, i)
		return
	}
	if i.Body == "" {
		fail(w, 422, "正文尚未就绪，请稍后同步")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	name := url.QueryEscape(fmt.Sprintf("收藏-%d.md", id))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"bookmark-%d.md\"; filename*=UTF-8''%s", id, name))
	writeBookmarkMarkdown(w, i)
}

func (a *app) cancelInsight(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		fail(w, 400, "无效编号")
		return
	}
	st, cancelled, err := a.cancelTask(id)
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 200, map[string]any{"id": id, "status": st, "cancelled": cancelled})
}

func writeBookmarkMarkdown(w io.Writer, i Item) {
	fmt.Fprintf(w, "# %s\n\n来源 %s\n\n## 中文摘要\n\n%s\n\n分类 %s\n\n建议标签 %s\n\n## 要点\n\n", escape(i.Title), escape(i.URL), escape(i.Summary), escape(i.Category), escape(strings.Join(i.Tags, "、")))
	for _, p := range i.Points {
		fmt.Fprintf(w, "- %s\n", escape(p))
	}
	fmt.Fprint(w, "\n## 正文\n\n")
	for _, line := range strings.Split(i.Body, "\n") {
		fmt.Fprintln(w, escape(line))
	}
}

func (a *app) exportBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int `json:"ids"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > 1000 {
		fail(w, 400, "请选择 1 至 1000 条记录进行批量导出")
		return
	}
	seen := make(map[int]bool, len(req.IDs))
	ids := make([]int, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 {
			fail(w, 400, "无效编号")
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	exported := make([]Item, 0, len(ids))
	skipped := 0
	for _, id := range ids {
		item, err := a.get(id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				skipped++
				continue
			}
			dbError(w, err)
			return
		}
		if strings.TrimSpace(item.Body) == "" {
			skipped++
			continue
		}
		exported = append(exported, item)
	}
	if len(exported) == 0 {
		fail(w, 422, "所选条目均暂无正文，无法导出 Markdown")
		return
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# 拾页批量导出\n\n导出篇数 %d\n\n跳过无正文或不存在条目 %d\n\n导出时间 %s\n", len(exported), skipped, time.Now().Format("2006-01-02 15:04:05"))
	for _, item := range exported {
		buf.WriteString("\n---\n\n")
		writeBookmarkMarkdown(&buf, item)
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Export-Count", strconv.Itoa(len(exported)))
	w.Header().Set("X-Export-Skipped", strconv.Itoa(skipped))
	name := url.QueryEscape(fmt.Sprintf("拾页批量导出-%d篇.md", len(exported)))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"bookmarks-batch-%d.md\"; filename*=UTF-8''%s", len(exported), name))
	_, _ = w.Write(buf.Bytes())
}

// Escape Markdown syntax, including HTML, reference links and fenced blocks.
func escape(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			b.WriteByte(' ')
			continue
		}
		if r < 128 && !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != ' ' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

var statuses = []string{"pending", "waiting_content", "running", "completed", "failed", "cancelled"}

func (a *app) stats(w http.ResponseWriter, r *http.Request) {
	a.gate.RLock()
	demo := a.cfg.provider == "demo"
	a.gate.RUnlock()
	m := map[string]any{"syncing": a.syncing.Load(), "demo": demo}
	for _, s := range statuses {
		m[s] = 0
	}
	var at, msg string
	err := a.db.QueryRow("SELECT last_sync_at,last_sync_error FROM meta").Scan(&at, &msg)
	if err != nil {
		dbError(w, err)
		return
	}
	m["last_sync_at"] = at
	m["last_sync_error"] = msg
	rows, err := a.db.Query("SELECT status,count(*) FROM items GROUP BY status")
	if err != nil {
		dbError(w, err)
		return
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var s string
		var n int
		if err = rows.Scan(&s, &n); err != nil {
			dbError(w, err)
			return
		}
		m[s] = n
		total += n
	}
	if rows.Err() != nil {
		dbError(w, rows.Err())
		return
	}
	m["total"] = total
	send(w, 200, m)
}
func (a *app) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, limit := 1, 20
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("limit") {
		limit, _ = strconv.Atoi(q.Get("limit"))
	}
	if page < 1 || page > 1<<30 || limit < 1 || limit > 100 || len(q.Get("q")) > 1024 {
		fail(w, 400, "无效分页或查询")
		return
	}
	where := " WHERE 1=1"
	args := []any{}
	if status := q.Get("status"); status != "" {
		valid := false
		for _, s := range statuses {
			if s == status {
				valid = true
			}
		}
		if !valid {
			fail(w, 400, "未知状态")
			return
		}
		where += " AND status=?"
		args = append(args, status)
	}
	for _, key := range []string{"category", "folder", "tag"} {
		if val := q.Get(key); val != "" {
			switch key {
			case "folder":
				where += " AND folder=?"
			case "category":
				where += " AND json_extract(result,'$.category')=?"
			case "tag":
				where += " AND EXISTS (SELECT 1 FROM json_each(result,'$.tags') WHERE value=?)"
			}
			args = append(args, val)
		}
	}
	for _, word := range strings.Fields(q.Get("q")) {
		if len(args) > 16 {
			fail(w, 400, "搜索词过多")
			return
		}
		where += ` AND instr(lower(title||' '||url||' '||body||' '||coalesce(json_extract(result,'$.summary'),'')||' '||coalesce(json_extract(result,'$.category'),'')||' '||coalesce(json_extract(result,'$.tags'),'')||' '||coalesce(json_extract(result,'$.key_points'),'')),lower(?))>0`
		args = append(args, word)
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		dbError(w, err)
		return
	}
	defer tx.Rollback()
	var total int
	list := []Item{}
	if len(args) > 0 {
		idRows, err := tx.QueryContext(r.Context(), "SELECT id FROM library"+where+" ORDER BY id DESC", args...)
		if err != nil {
			dbError(w, err)
			return
		}
		var ids []int
		for idRows.Next() {
			var id int
			if err = idRows.Scan(&id); err != nil {
				idRows.Close()
				dbError(w, err)
				return
			}
			ids = append(ids, id)
		}
		idErr := idRows.Err()
		idRows.Close()
		if idErr != nil {
			dbError(w, idErr)
			return
		}
		total = len(ids)
		offset := (page - 1) * limit
		if offset < total {
			end := min(offset+limit, total)
			pageIDs := ids[offset:end]
			placeholders := strings.TrimRight(strings.Repeat("?,", len(pageIDs)), ",")
			qArgs := make([]any, len(pageIDs))
			for idx, id := range pageIDs {
				qArgs[idx] = id
			}
			rows, err := tx.QueryContext(r.Context(), "SELECT "+columns+" FROM library WHERE id IN ("+placeholders+") ORDER BY id DESC", qArgs...)
			if err != nil {
				dbError(w, err)
				return
			}
			defer rows.Close()
			for rows.Next() {
				i, err := scan(rows, false)
				if err != nil {
					dbError(w, err)
					return
				}
				a.attachItemProgress(&i)
				list = append(list, i)
			}
			if rows.Err() != nil {
				dbError(w, rows.Err())
				return
			}
		}
	} else {
		if err = tx.QueryRowContext(r.Context(), "SELECT count(*) FROM library").Scan(&total); err != nil {
			dbError(w, err)
			return
		}
		rows, err := tx.QueryContext(r.Context(), "SELECT "+columns+" FROM library ORDER BY id DESC LIMIT ? OFFSET ?", limit, (page-1)*limit)
		if err != nil {
			dbError(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			i, err := scan(rows, false)
			if err != nil {
				dbError(w, err)
				return
			}
			a.attachItemProgress(&i)
			list = append(list, i)
		}
		if rows.Err() != nil {
			dbError(w, rows.Err())
			return
		}
	}
	tx.Rollback()
	send(w, 200, map[string]any{"items": list, "total": total})
}
