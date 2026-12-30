package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Upstream IDs and local IDs occupy disjoint ranges safe for JS integers.
const localBase = 1 << 52

func (a *app) migrate() error {
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var version int
	if e = tx.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return e
	}
	if version > 2 {
		return invalid
	}
	if version == 0 {
		_, e = tx.Exec(`
 CREATE TABLE folders(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL,parent INTEGER);
 CREATE UNIQUE INDEX sibling ON folders(ifnull(parent,0),name);
 CREATE TABLE hidden(id INTEGER PRIMARY KEY);
 CREATE TABLE sequence(id INTEGER PRIMARY KEY AUTOINCREMENT);
 ALTER TABLE items ADD COLUMN alias TEXT;
 ALTER TABLE items ADD COLUMN patch TEXT NOT NULL DEFAULT '{}';
 ALTER TABLE items ADD COLUMN folder INTEGER;
 ALTER TABLE items ADD COLUMN local INTEGER NOT NULL DEFAULT 0;
 CREATE UNIQUE INDEX local_url ON items(url) WHERE local=1;
 CREATE VIEW library AS SELECT id,coalesce(alias,title) title,url,body,status,error,json_patch(result,patch) result,folder,local FROM items;
 PRAGMA user_version=1;`)
		if e != nil {
			return e
		}
		version = 1
	}
	if version == 1 {
		_, e = tx.Exec(`
 ALTER TABLE items ADD COLUMN canonical_url TEXT NOT NULL DEFAULT '';
 ALTER TABLE items ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
 CREATE INDEX IF NOT EXISTS idx_items_folder ON items(folder);
 CREATE INDEX IF NOT EXISTS idx_items_status_id ON items(status,id DESC);
 CREATE INDEX IF NOT EXISTS idx_items_canonical_url ON items(canonical_url);
 CREATE INDEX IF NOT EXISTS idx_items_url ON items(url);
 CREATE INDEX IF NOT EXISTS idx_items_updated_at ON items(updated_at DESC);`)
		if e != nil {
			return e
		}
		type urlRow struct {
			id  int
			url string
		}
		rows, err := tx.Query("SELECT id,url FROM items")
		if err != nil {
			return err
		}
		var existing []urlRow
		for rows.Next() {
			var r urlRow
			if err = rows.Scan(&r.id, &r.url); err != nil {
				rows.Close()
				return err
			}
			existing = append(existing, r)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return rowsErr
		}
		for _, r := range existing {
			if _, err = tx.Exec("UPDATE items SET canonical_url=? WHERE id=?", canonicalizeURL(r.url), r.id); err != nil {
				return err
			}
		}
		if _, e = tx.Exec("PRAGMA user_version=2;"); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 65536)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(w, 413, "请求体过大")
			return false
		}
		fail(w, 400, "参数错误或过长")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(w, 413, "请求体过大")
			return false
		}
		fail(w, 400, "参数错误或过长")
		return false
	}
	return true
}

type folder struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Parent *int   `json:"parent"`
}

func (a *app) catalog(w http.ResponseWriter, r *http.Request) {
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		dbError(w, e)
		return
	}
	defer tx.Rollback()
	list := []folder{}
	rows, e := tx.Query("SELECT id,name,parent FROM folders ORDER BY name")
	if e != nil {
		dbError(w, e)
		return
	}
	for rows.Next() {
		var f folder
		if e = rows.Scan(&f.ID, &f.Name, &f.Parent); e != nil {
			rows.Close()
			dbError(w, e)
			return
		}
		list = append(list, f)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		dbError(w, rowsErr)
		return
	}
	out := map[string]any{"folders": list}
	for k, q := range map[string]string{"tags": "SELECT DISTINCT value FROM library,json_each(result,'$.tags') ORDER BY 1", "categories": "SELECT DISTINCT json_extract(result,'$.category') FROM library WHERE json_extract(result,'$.category')<>'' ORDER BY 1"} {
		rows, e = tx.Query(q)
		if e != nil {
			dbError(w, e)
			return
		}
		vals := []string{}
		for rows.Next() {
			var s string
			if e = rows.Scan(&s); e != nil {
				rows.Close()
				dbError(w, e)
				return
			}
			vals = append(vals, s)
		}
		rowsErr = rows.Err()
		rows.Close()
		if rowsErr != nil {
			dbError(w, rowsErr)
			return
		}
		out[k] = vals
	}
	send(w, 200, out)
}

func clean(tags []string) ([]string, error) {
	out := []string{}
	for _, s := range tags {
		s = strings.TrimSpace(s)
		if len(s) > 96 {
			return nil, invalid
		}
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > 64 {
		return nil, invalid
	}
	return out, nil
}
func validParent(tx *sql.Tx, id int, parent *int) bool {
	seen := map[int]bool{id: true}
	for parent != nil {
		n := *parent
		if n < 1 || seen[n] {
			return false
		}
		seen[n] = true
		if tx.QueryRow("SELECT parent FROM folders WHERE id=?", n).Scan(&parent) != nil {
			return false
		}
	}
	return true
}

type duplicateInfo struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Status string `json:"status"`
}

func findDuplicateByCanonical(q interface {
	QueryRow(string, ...any) *sql.Row
}, canonURL string) (*duplicateInfo, error) {
	if canonURL == "" {
		return nil, nil
	}
	var dup duplicateInfo
	err := q.QueryRow("SELECT l.id,l.title,l.url,l.status FROM library l JOIN items i ON i.id=l.id WHERE i.canonical_url=? LIMIT 1", canonURL).Scan(&dup.ID, &dup.Title, &dup.URL, &dup.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &dup, nil
}

func (a *app) book(w http.ResponseWriter, r *http.Request) {
	var b struct {
		URL       string   `json:"url"`
		Title     string   `json:"title"`
		Category  string   `json:"category"`
		Tags      []string `json:"tags"`
		Folder    *int     `json:"folder"`
		Manual    bool     `json:"manual"`
		Body      *string  `json:"body"`
		Reanalyze bool     `json:"reanalyze"`
	}
	if !decodeLimit(w, r, &b, 2<<20) {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	add := r.PathValue("id") == ""
	tags, e := clean(b.Tags)
	b.Title = strings.TrimSpace(b.Title)
	b.Category = strings.TrimSpace(b.Category)
	if e != nil || len(b.Title) > 2048 || len(b.Category) > 120 ||
		!utf8.ValidString(b.Title) || hasDisallowedControl(b.Title, false) ||
		!utf8.ValidString(b.Category) || hasDisallowedControl(b.Category, false) ||
		(!add && (id <= 0 || b.Title == "")) {
		fail(w, 400, "请检查标题、分类和标签长度或字符")
		return
	}
	var cleanBody string
	if b.Body != nil {
		cleanBody, e = validateManualBody(*b.Body)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
	}
	var article Item
	var canonURL string
	if add {
		a.gate.RLock()
		demo := a.cfg.password == ""
		a.gate.RUnlock()
		if demo {
			fail(w, 403, "添加网页需要开启本地认证")
			return
		}
		rawURL := strings.TrimSpace(b.URL)
		if b.Manual {
			canonURL, e = validatePublicURL(r.Context(), rawURL)
			if e != nil {
				fail(w, 422, fetchErrorMessage(e))
				return
			}
			u, _ := url.Parse(canonURL)
			title := b.Title
			if title == "" && u != nil {
				title = u.Hostname()
			}
			article = Item{Title: title, URL: canonURL, Body: cleanBody}
		} else {
			canonURL, e = normalizeBookmarkURL(rawURL)
			if e != nil {
				fail(w, 422, fetchErrorMessage(e))
				return
			}
			dup, err := findDuplicateByCanonical(a.db, canonURL)
			if err != nil {
				dbError(w, err)
				return
			}
			if dup != nil {
				send(w, 409, map[string]any{"error": "该链接已收藏，请勿重复添加", "duplicate": dup})
				return
			}
			article, e = fetchArticle(r.Context(), rawURL)
			if e != nil {
				fail(w, 422, fetchErrorMessage(e))
				return
			}
			article.URL = canonURL
		}
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		dbError(w, e)
		return
	}
	defer tx.Rollback()
	if !validParent(tx, 0, b.Folder) {
		fail(w, 400, "文件夹不存在")
		return
	}
	now := time.Now().Unix()
	finalStatus := ""
	if add {
		dup, err := findDuplicateByCanonical(tx, canonURL)
		if err != nil {
			dbError(w, err)
			return
		}
		if dup != nil {
			send(w, 409, map[string]any{"error": "该链接已收藏，请勿重复添加", "duplicate": dup})
			return
		}
		e = tx.QueryRow("INSERT INTO sequence DEFAULT VALUES RETURNING id").Scan(&id)
		if e != nil {
			dbError(w, e)
			return
		}
		id += localBase
		finalStatus = "pending"
		if strings.TrimSpace(article.Body) == "" {
			finalStatus = "waiting_content"
		}
		_, e = tx.Exec("INSERT INTO items(id,title,url,canonical_url,body,fingerprint,generation,status,local,updated_at) VALUES(?,?,?,?,?,?,?,?,1,?)", id, article.Title, article.URL, canonURL, article.Body, rand.Text(), rand.Text(), finalStatus, now)
		if e != nil {
			fail(w, 409, "未能新增，请检查网址是否重复")
			return
		}
	}
	patch := map[string]any{}
	if !add || len(tags) > 0 {
		patch["tags"] = tags
	}
	if !add || b.Category != "" {
		patch["category"] = b.Category
	}
	raw, _ := json.Marshal(patch)
	var cancelID int
	if !add {
		var oldBody, oldStatus string
		if err := tx.QueryRow("SELECT body,status FROM items WHERE id=?", id).Scan(&oldBody, &oldStatus); err != nil {
			dbError(w, err)
			return
		}
		finalStatus = oldStatus
		res, e := tx.Exec("UPDATE items SET alias=nullif(?,''),patch=?,folder=?,updated_at=? WHERE id=?", b.Title, string(raw), b.Folder, now, id)
		if e != nil {
			dbError(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			dbError(w, sql.ErrNoRows)
			return
		}
		if b.Body != nil {
			if cleanBody == "" {
				finalStatus = "waiting_content"
				cancelID = id
				_, e = tx.Exec("UPDATE items SET body='',status='waiting_content',generation=?,result='{}',error='',attempt=0,due=0,updated_at=? WHERE id=?", rand.Text(), now, id)
			} else if cleanBody != oldBody {
				finalStatus = "pending"
				cancelID = id
				_, e = tx.Exec("UPDATE items SET body=?,status='pending',generation=?,result='{}',error='',attempt=0,due=0,updated_at=? WHERE id=?", cleanBody, rand.Text(), now, id)
			} else if b.Reanalyze || oldStatus == "waiting_content" {
				finalStatus = "pending"
				_, e = tx.Exec("UPDATE items SET body=?,status='pending',generation=?,error='',attempt=0,due=0,updated_at=? WHERE id=?", cleanBody, rand.Text(), now, id)
			} else {
				_, e = tx.Exec("UPDATE items SET body=?,updated_at=? WHERE id=?", cleanBody, now, id)
			}
			if e != nil {
				dbError(w, e)
				return
			}
		} else if b.Reanalyze && strings.TrimSpace(oldBody) != "" && oldStatus != "pending" && oldStatus != "running" {
			finalStatus = "pending"
			if _, e = tx.Exec("UPDATE items SET status='pending',generation=?,error='',attempt=0,due=0,updated_at=? WHERE id=?", rand.Text(), now, id); e != nil {
				dbError(w, e)
				return
			}
		}
	} else {
		res, e := tx.Exec("UPDATE items SET alias=nullif(?,''),patch=?,folder=?,updated_at=? WHERE id=?", b.Title, string(raw), b.Folder, now, id)
		if e != nil {
			dbError(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			dbError(w, sql.ErrNoRows)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		dbError(w, e)
		return
	}
	if cancelID > 0 {
		a.cancelActiveTask(cancelID)
	}
	send(w, 200, map[string]any{"id": id, "status": finalStatus})
}

type action struct {
	Action, Name, Tag string
	ID                int
	IDs               []int
	Parent            *int
}

func (a *app) actions(w http.ResponseWriter, r *http.Request) {
	var x action
	if !decode(w, r, &x) {
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		dbError(w, e)
		return
	}
	defer tx.Rollback()
	x.Name = strings.TrimSpace(x.Name)
	x.Tag = strings.TrimSpace(x.Tag)
	if e = x.apply(tx); e != nil {
		fail(w, 409, "操作未保存，请检查名称、目标目录、记录和正文是否可用")
		return
	}
	if e = tx.Commit(); e != nil {
		dbError(w, e)
		return
	}
	if x.Action == "delete" {
		for _, id := range x.IDs {
			a.cancelActiveTask(id)
		}
	}
	w.WriteHeader(204)
}
func (x action) apply(tx *sql.Tx) error {
	if len(x.Name) > 96 || len(x.Tag) > 96 || len(x.IDs) > 1000 {
		return invalid
	}
	one := func(q string, args ...any) error {
		res, e := tx.Exec(q, args...)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if n != 1 {
			return invalid
		}
		return e
	}
	switch x.Action {
	case "createFolder", "renameFolder", "moveFolder", "deleteFolder":
		if x.Action == "createFolder" {
			if x.Name == "" || !validParent(tx, 0, x.Parent) {
				return invalid
			}
			return one("INSERT INTO folders(name,parent) VALUES(?,?)", x.Name, x.Parent)
		}
		if x.ID < 1 {
			return invalid
		}
		switch x.Action {
		case "renameFolder":
			if x.Name == "" {
				return invalid
			}
			return one("UPDATE folders SET name=? WHERE id=?", x.Name, x.ID)
		case "moveFolder":
			if !validParent(tx, x.ID, x.Parent) {
				return invalid
			}
			return one("UPDATE folders SET parent=? WHERE id=?", x.Parent, x.ID)
		case "deleteFolder":
			if _, e := tx.Exec("UPDATE items SET folder=NULL WHERE folder=?", x.ID); e != nil {
				return e
			}
			if _, e := tx.Exec("UPDATE folders SET parent=NULL WHERE parent=?", x.ID); e != nil {
				return e
			}
			return one("DELETE FROM folders WHERE id=?", x.ID)
		}
	case "renameTag", "deleteTag":
		if x.Tag == "" || x.Action == "renameTag" && x.Name == "" {
			return invalid
		}
		rows, e := tx.Query("SELECT id FROM library WHERE EXISTS(SELECT 1 FROM json_each(result,'$.tags') WHERE value=?)", x.Tag)
		if e != nil {
			return e
		}
		x.IDs = nil
		for rows.Next() {
			var id int
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return e
			}
			x.IDs = append(x.IDs, id)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return rowsErr
		}
	case "move":
		if !validParent(tx, 0, x.Parent) {
			return invalid
		}
	case "tag", "untag":
		if x.Tag == "" {
			return invalid
		}
	case "delete", "analyze":
	default:
		return invalid
	}
	if len(x.IDs) == 0 {
		return invalid
	}
	for _, id := range x.IDs {
		var e error
		switch x.Action {
		case "delete":
			if _, e = tx.Exec("INSERT OR IGNORE INTO hidden SELECT id FROM items WHERE id=? AND local=0", id); e == nil {
				e = one("DELETE FROM items WHERE id=?", id)
			}
		case "move":
			e = one("UPDATE items SET folder=? WHERE id=?", x.Parent, id)
		case "analyze":
			e = one("UPDATE items SET status='pending',generation=?,error='',attempt=0,due=0 WHERE id=? AND body<>'' AND status NOT IN ('pending','running')", rand.Text(), id)
		default:
			i, err := scan(tx.QueryRow("SELECT "+columns+" FROM library WHERE id=?", id), false)
			if err != nil {
				return err
			}
			tags := slices.DeleteFunc(i.Tags, func(s string) bool { return s == x.Tag })
			if x.Action == "tag" {
				tags = append(tags, x.Tag)
			} else if x.Action == "renameTag" {
				tags = append(tags, x.Name)
			}
			tags, err = clean(tags)
			if err != nil {
				return err
			}
			raw, _ := json.Marshal(tags)
			e = one("UPDATE items SET patch=json_set(patch,'$.tags',json(?)) WHERE id=?", string(raw), id)
		}
		if e != nil {
			return e
		}
	}
	return nil
}
