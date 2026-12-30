package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

type draft struct {
	Provider, Endpoint, Model, Source, Access, Key string
	Demo                                           bool
	HasAccess                                      bool `json:"has_access"`
	HasKey                                         bool `json:"has_key"`
	AllowRemote                                    bool `json:"allow_remote"`
	AllowCompatible                                bool `json:"allow_compatible"`
}

func (a *app) settings(w http.ResponseWriter, r *http.Request) {
	a.gate.RLock()
	old := a.cfg
	a.gate.RUnlock()
	if r.Method == "GET" {
		send(w, 200, map[string]any{"source": old.source, "provider": old.provider, "model": old.model, "endpoint": old.endpoint, "has_access": old.token != "", "has_key": old.key != "", "demo": old.provider == "demo", "allow_remote": os.Getenv("ALLOW_REMOTE") == "1", "allow_compatible": os.Getenv("ALLOW_COMPATIBLE") == "1"})
		return
	}
	if old.password == "" {
		fail(w, 403, "演示模式不允许更改连接")
		return
	}
	var d draft
	if !decode(w, r, &d) {
		return
	}
	d.Provider = strings.TrimSpace(d.Provider)
	d.Source = strings.TrimRight(strings.TrimSpace(d.Source), "/")
	d.Endpoint = strings.TrimRight(strings.TrimSpace(d.Endpoint), "/")
	if old.source != "" && old.source != d.Source {
		fail(w, 409, "此库已绑定其他 Shiori 地址")
		return
	}
	if d.Access == "" && old.source == d.Source {
		d.Access = old.token
	}
	if d.Key == "" && old.endpoint == d.Endpoint && old.provider == d.Provider {
		d.Key = old.key
	}
	target := r.PathValue("target")
	if target == "shiori" {
		d.Provider = "offline"
	} else if target == "model" {
		d.Source = ""
		d.Access = ""
	}
	env := map[string]string{"SHIORI_URL": d.Source, "SHIORI_TOKEN": d.Access, "APP_PASSWORD": old.password, "AI_BASE_URL": d.Endpoint, "AI_MODEL": strings.TrimSpace(d.Model), "AI_PROVIDER": d.Provider, "AI_API_KEY": d.Key}
	c, e := configFrom(func(k string) string {
		switch k {
		case "ALLOW_REMOTE":
			if os.Getenv(k) == "1" && d.AllowRemote {
				return "1"
			}
			return ""
		case "ALLOW_COMPATIBLE":
			if os.Getenv(k) == "1" && d.AllowCompatible {
				return "1"
			}
			return ""
		case "ALLOW_LOCAL_SHORT_PASSWORD":
			if old.localShortPassword {
				return "1"
			}
			return ""
		}
		return env[k]
	})
	if e != nil || c.provider == "demo" || d.Provider == "" || (target == "shiori" && c.source == "") || (target == "model" && c.provider == "offline") {
		fail(w, 400, "请检查服务地址、启动授权、凭据和模型名")
		return
	}
	c.webDir = old.webDir
	if target != "" {
		testCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		switch target {
		case "shiori":
			var p struct {
				Items *[]json.RawMessage
				Total *int
			}
			_, e = call(testCtx, c.source+"/api/v1/bookmarks?page=1&limit=1", c.token, nil, &p)
			if p.Items == nil || p.Total == nil {
				e = invalid
			}
		case "model":
			_, e = (&app{cfg: c}).analyze(testCtx, "合成连接测试。阅读笔记有助于复习。每天整理资料，按主题分类。")
		default:
			e = invalid
		}
		if e != nil {
			fail(w, 422, "测试未通过，请检查服务、权限和响应格式")
			return
		}
		w.WriteHeader(204)
		return
	}
	if !a.gate.TryLock() {
		fail(w, 409, "正在分析或同步，完成后重试")
		return
	}
	defer a.gate.Unlock()
	if a.cfg != old {
		fail(w, 409, "配置已变更，请刷新")
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		dbError(w, e)
		return
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE meta SET source=?", c.source); e != nil {
		dbError(w, e)
		return
	}
	routingChanged := c.provider != old.provider || c.endpoint != old.endpoint || c.model != old.model || c.key != old.key
	if routingChanged {
		if _, e = tx.Exec("UPDATE items SET status='cancelled',generation=? WHERE status IN ('pending','running')", rand.Text()); e != nil {
			dbError(w, e)
			return
		}
		if _, e = tx.Exec("UPDATE routing SET target=?", c.provider+"|"+c.endpoint+"|"+c.model); e != nil {
			dbError(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		dbError(w, e)
		return
	}
	a.cfg = c
	if routingChanged {
		a.cancelAllActiveTasks()
	}
	w.WriteHeader(204)
}
