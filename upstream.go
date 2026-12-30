package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var invalid = errors.New("invalid upstream response")

func call(ctx context.Context, path, token string, payload, out any) (int, error) {
	var body io.Reader
	method := "GET"
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, path, body)
	if err != nil {
		return 0, invalid
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, invalid
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		var message struct{ Error string }
		data, e := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if e == nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") && json.Unmarshal(data, &message) == nil && message.Error == "Bookmark not found" {
			return 404, invalid
		}
		return 0, invalid
	}
	if resp.StatusCode != 200 {
		return resp.StatusCode, invalid
	}
	const max = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(raw) > max {
		return 200, invalid
	}
	return 200, json.Unmarshal(raw, out)
}

func validURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http")
}
func (a *app) syncAll(ctx context.Context) error {
	if a.cfg.provider == "demo" {
		return a.seed()
	}
	base := a.cfg.source + "/api/v1/bookmarks"
	seen := map[int]bool{}
	total := -1
	incomplete := false
	for page := 1; ; page++ {
		var p struct {
			Items *[]struct {
				ID         int
				Title, URL string
			}
			Total *int
		}
		_, err := call(ctx, fmt.Sprintf("%s?page=%d&limit=100", base, page), a.cfg.token, nil, &p)
		if err != nil || p.Items == nil || p.Total == nil || *p.Total < 0 || (*p.Total != total && page > 1) {
			return invalid
		}
		total = *p.Total
		if len(*p.Items) != min(total-len(seen), 100) {
			return invalid
		}
		for _, b := range *p.Items {
			if b.ID <= 0 || b.ID >= localBase || seen[b.ID] {
				return invalid
			}
			seen[b.ID] = true
			if !validURL(b.URL) {
				incomplete = true
				continue
			}
			var data struct{ Content *string }
			_, err = call(ctx, fmt.Sprintf("%s/%d/readable", base, b.ID), a.cfg.token, nil, &data)
			if err != nil || data.Content == nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				incomplete = true
				continue
			}
			if err = a.save(Item{ID: b.ID, Title: b.Title, URL: b.URL, Body: *data.Content}); err != nil {
				return err
			}
		}
		if len(seen) == total {
			break
		}
	}
	if incomplete {
		return invalid
	}
	rows, err := a.db.Query("SELECT id FROM items WHERE local=0")
	if err != nil {
		return err
	}
	defer rows.Close()
	var missing []int
	for rows.Next() {
		var id int
		if err = rows.Scan(&id); err != nil {
			return err
		}
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	// A changed offset can hide an existing record. Only a confirmed 404 permits deletion.
	for _, id := range missing {
		code, _ := call(ctx, fmt.Sprintf("%s/%d", base, id), a.cfg.token, nil, new(Item))
		if code != 404 {
			return invalid
		}
	}
	if len(missing) == 0 {
		return nil
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range missing {
		if _, err = tx.Exec("DELETE FROM items WHERE id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (a *app) analyze(ctx context.Context, body string) (Analysis, error) {
	return a.analyzeWithProgress(ctx, body, nil)
}

func (a *app) analyzeWithProgress(ctx context.Context, body string, onProgress func(AnalysisProgress)) (Analysis, error) {
	return analyzeDocument(ctx, a.cfg, body, a.policy, onProgress)
}
