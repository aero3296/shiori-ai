package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type Analysis struct {
	Summary  string            `json:"summary"`
	Tags     []string          `json:"tags"`
	Category string            `json:"category"`
	Points   []string          `json:"key_points"`
	Meta     *AnalysisProgress `json:"meta,omitempty"`
}
type Item struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Analysis
	Progress *AnalysisProgress `json:"progress,omitempty"`
	Status   string            `json:"status"`
	Error    string            `json:"error"`
	Body     string            `json:"body,omitempty"`
	Folder   *int              `json:"folder"`
	Local    bool              `json:"local"`
}

type activeTask struct {
	generation string
	cancel     context.CancelFunc
}

type app struct {
	gate               sync.RWMutex
	db                 *sql.DB
	cfg                config
	policy             ChunkPolicy
	webDir             string
	leaseDuration      time.Duration
	leaseRenewInterval time.Duration
	syncing            atomic.Bool
	wg                 sync.WaitGroup
	ctx                context.Context
	authLim            *authLimiter
	activeMu           sync.Mutex
	activeTasks        map[int]activeTask
	progressMu         sync.RWMutex
	progressMap        map[int]AnalysisProgress
}

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;
PRAGMA secure_delete=ON;
CREATE TABLE IF NOT EXISTS meta(id INTEGER PRIMARY KEY, source TEXT, last_sync_at TEXT DEFAULT '',last_sync_error TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS items(
 id INTEGER PRIMARY KEY,title TEXT NOT NULL,url TEXT NOT NULL,body TEXT NOT NULL,
 fingerprint TEXT NOT NULL,generation TEXT NOT NULL,status TEXT NOT NULL,
 result TEXT NOT NULL DEFAULT '{}',error TEXT NOT NULL DEFAULT '',attempt INTEGER DEFAULT 0,due INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS queue ON items(status,due);`

func open(ctx context.Context, c config) (*app, error) {
	db, err := sql.Open("sqlite", c.path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=secure_delete(ON)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	webDir := strings.TrimSpace(c.webDir)
	if webDir == "" {
		webDir = "web/dist"
	}
	a := &app{
		db:                 db,
		cfg:                c,
		policy:             defaultChunkPolicy(),
		webDir:             webDir,
		leaseDuration:      150 * time.Second,
		leaseRenewInterval: 40 * time.Second,
		ctx:                ctx,
		authLim:            newAuthLimiter(),
		activeTasks:        make(map[int]activeTask),
		progressMap:        make(map[int]AnalysisProgress),
	}
	if _, err = db.Exec(schema); err == nil {
		_, err = db.Exec("INSERT OR IGNORE INTO meta(id,source) VALUES(1,?)", c.source)
	}
	if err == nil {
		var s string
		err = db.QueryRow("SELECT source FROM meta WHERE id=1").Scan(&s)
		if err == nil && c.source == "" && s != "demo" {
			a.cfg.source = s
		} else if err == nil && s != c.source {
			err = errors.New("数据库属于其他来源")
		}
	}
	if err == nil {
		err = a.migrate()
	}
	// Never resume queued text against a newly configured model endpoint without a fresh sync.
	if err == nil {
		_, err = db.Exec("CREATE TABLE IF NOT EXISTS routing(id INTEGER PRIMARY KEY, target TEXT)")
	}
	if err == nil {
		target := c.provider + "|" + c.endpoint + "|" + c.model
		_, err = db.Exec("UPDATE items SET status='cancelled',generation=? WHERE status IN ('pending','running') AND EXISTS(SELECT 1 FROM routing WHERE target<>?)", rand.Text(), target)
		if err == nil {
			_, err = db.Exec("INSERT OR REPLACE INTO routing(id,target) VALUES(1,?)", target)
		}
	}
	if err == nil {
		_, err = db.Exec("UPDATE items SET status='pending',due=0 WHERE status='running'")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return a, nil
}
func (a *app) close() error {
	if a == nil || a.db == nil {
		return nil
	}
	_, _ = a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return a.db.Close()
}
func (a *app) save(i Item) error {
	body := strings.TrimSpace(i.Body)
	state := "pending"
	if body == "" {
		state = "waiting_content"
	}
	now := time.Now().Unix()
	canon := canonicalizeURL(i.URL)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{i.URL, i.Title, body, a.cfg.provider, a.cfg.endpoint, a.cfg.model, "zh-v1"}, "\x00"))))
	_, err := a.db.Exec(`INSERT INTO items(id,title,url,canonical_url,body,fingerprint,generation,status,updated_at) SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM hidden WHERE id=?)
 ON CONFLICT(id) DO UPDATE SET title=excluded.title,url=excluded.url,canonical_url=excluded.canonical_url,body=excluded.body,fingerprint=excluded.fingerprint,generation=excluded.generation,status=excluded.status,result='{}',error='',attempt=0,due=0,updated_at=excluded.updated_at
 WHERE items.fingerprint<>excluded.fingerprint OR items.status='cancelled'`, i.ID, i.Title, i.URL, canon, body, hash, rand.Text(), state, now, i.ID)
	return err
}

const columns = "id,title,url,status,error,result,folder,local"

type scanner interface{ Scan(...any) error }

func scan(s scanner, withBody bool) (Item, error) {
	var i Item
	var raw string
	args := []any{&i.ID, &i.Title, &i.URL, &i.Status, &i.Error, &raw, &i.Folder, &i.Local}
	if withBody {
		args = append(args, &i.Body)
	}
	err := s.Scan(args...)
	i.Tags = []string{}
	i.Points = []string{}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &i.Analysis)
		if i.Tags == nil {
			i.Tags = []string{}
		}
		if i.Points == nil {
			i.Points = []string{}
		}
	}
	return i, err
}
func (a *app) get(id int) (Item, error) {
	return scan(a.db.QueryRow("SELECT "+columns+",body FROM library WHERE id=?", id), true)
}
func (a *app) retry(id int) error {
	res, err := a.db.Exec(`UPDATE items SET status=CASE WHEN body='' THEN 'waiting_content' ELSE 'pending' END,
 generation=?,error='',attempt=0,due=0 WHERE id=? AND status NOT IN ('running','pending')`, rand.Text(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = a.get(id)
	}
	return err
}

func (a *app) setProgress(id int, p AnalysisProgress) {
	a.progressMu.Lock()
	if a.progressMap != nil {
		a.progressMap[id] = p
	}
	a.progressMu.Unlock()
}

func (a *app) clearProgress(id int) {
	a.progressMu.Lock()
	delete(a.progressMap, id)
	a.progressMu.Unlock()
}

func (a *app) getProgress(id int) (AnalysisProgress, bool) {
	a.progressMu.RLock()
	p, ok := a.progressMap[id]
	a.progressMu.RUnlock()
	return p, ok
}

func (a *app) attachItemProgress(item *Item) {
	if item == nil {
		return
	}
	if live, ok := a.getProgress(item.ID); ok && item.Status == "running" {
		cp := live
		item.Progress = &cp
		return
	}
	var provider string
	var policy ChunkPolicy
	a.gate.RLock()
	provider = a.cfg.provider
	policy = a.policy
	a.gate.RUnlock()

	if item.Meta != nil {
		cp := *item.Meta
		if item.Body != "" && (cp.BodyRunes == 0 || cp.EstimatedCalls == 0) {
			est := estimateAnalysisProgress(item.Body, provider, policy)
			if cp.BodyRunes == 0 {
				cp.BodyRunes = est.BodyRunes
			}
			if cp.EstimatedCalls == 0 {
				cp.EstimatedCalls = est.EstimatedCalls
			}
			if cp.TotalChunks == 0 {
				cp.TotalChunks = est.TotalChunks
			}
		}
		item.Progress = &cp
		return
	}
	if item.Body != "" {
		est := estimateAnalysisProgress(item.Body, provider, policy)
		if est.BodyRunes > 0 {
			if item.Status == "pending" {
				est.Stage = "queued"
			}
			item.Progress = &est
		}
	}
}

func (a *app) registerActiveTask(id int, gen string, cancel context.CancelFunc) {
	a.activeMu.Lock()
	if a.activeTasks != nil {
		a.activeTasks[id] = activeTask{generation: gen, cancel: cancel}
	}
	a.activeMu.Unlock()
}

func (a *app) unregisterActiveTask(id int, gen string) {
	a.activeMu.Lock()
	if cur, ok := a.activeTasks[id]; ok && cur.generation == gen {
		delete(a.activeTasks, id)
	}
	a.activeMu.Unlock()
}

func (a *app) cancelActiveTask(id int) {
	a.activeMu.Lock()
	t, ok := a.activeTasks[id]
	if ok {
		delete(a.activeTasks, id)
	}
	a.activeMu.Unlock()
	if ok && t.cancel != nil {
		t.cancel()
	}
	a.clearProgress(id)
}

func (a *app) cancelAllActiveTasks() {
	a.activeMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(a.activeTasks))
	for id, t := range a.activeTasks {
		if t.cancel != nil {
			cancels = append(cancels, t.cancel)
		}
		delete(a.activeTasks, id)
	}
	a.activeMu.Unlock()
	a.progressMu.Lock()
	clear(a.progressMap)
	a.progressMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (a *app) cancelTask(id int) (string, bool, error) {
	now := time.Now().Unix()
	res, err := a.db.Exec(
		"UPDATE items SET status='cancelled',generation=?,error='已手动取消分析',due=0,updated_at=? WHERE id=? AND status IN ('pending','running')",
		rand.Text(), now, id,
	)
	if err != nil {
		return "", false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		a.cancelActiveTask(id)
		return "cancelled", true, nil
	}
	item, err := a.get(id)
	if err != nil {
		return "", false, err
	}
	return item.Status, false, nil
}

func hasValidStoredSummary(rawResult string) bool {
	if strings.TrimSpace(rawResult) == "" || strings.TrimSpace(rawResult) == "{}" {
		return false
	}
	var x Analysis
	if json.Unmarshal([]byte(rawResult), &x) != nil {
		return false
	}
	return strings.TrimSpace(x.Summary) != ""
}
func (a *app) start(fn func()) {
	a.wg.Add(1)
	go func() { defer a.wg.Done(); fn() }()
}
func (a *app) syncNow() {
	if !a.syncing.CompareAndSwap(false, true) {
		return
	}
	a.start(func() {
		defer a.syncing.Store(false)
		a.gate.RLock()
		defer a.gate.RUnlock()
		err := a.syncAll(a.ctx)
		if err != nil {
			_, err = a.db.Exec("UPDATE meta SET last_sync_error='同步未完成，请检查连接、凭据和分页数据'")
		} else {
			_, err = a.db.Exec("UPDATE meta SET last_sync_error='',last_sync_at=?", time.Now().UTC().Format(time.RFC3339))
		}
		if err != nil {
			log.Print("无法记录同步状态")
		}
	})
}
func (a *app) worker() {
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
		if err := a.process(); err != nil && !errors.Is(err, sql.ErrNoRows) {
			log.Print("队列数据库操作失败")
		}
	}
}
func (a *app) process() error {
	a.gate.RLock()
	defer a.gate.RUnlock()
	leaseDur := a.leaseDuration
	if leaseDur <= 0 {
		leaseDur = 150 * time.Second
	}
	leaseSecs := max(int64(1), int64(leaseDur/time.Second))
	renewInterval := a.leaseRenewInterval
	if renewInterval <= 0 {
		renewInterval = 40 * time.Second
	}
	var id, attempt int
	var body, gen, prevResult string
	err := a.db.QueryRow(`UPDATE items SET status='running',attempt=attempt+1,generation=?,due=? WHERE id=(
 SELECT id FROM items WHERE status IN ('pending','running') AND due<=? ORDER BY due,id LIMIT 1)
 RETURNING id,body,generation,attempt,result`, rand.Text(), time.Now().Unix()+leaseSecs, time.Now().Unix()).Scan(&id, &body, &gen, &attempt, &prevResult)
	if err != nil {
		return err
	}

	taskCtx, taskCancel := context.WithCancel(a.ctx)
	a.registerActiveTask(id, gen, taskCancel)
	defer func() {
		taskCancel()
		a.unregisterActiveTask(id, gen)
		a.clearProgress(id)
	}()

	// Heartbeat extends the running lease for long chunked jobs and aborts early if cancelled/superseded.
	hbStop := make(chan struct{})
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		ticker := time.NewTicker(renewInterval)
		defer ticker.Stop()
		for {
			select {
			case <-hbStop:
				return
			case <-taskCtx.Done():
				return
			case <-ticker.C:
				now := time.Now().Unix()
				res, hbErr := a.db.ExecContext(taskCtx, "UPDATE items SET due=?,updated_at=? WHERE id=? AND generation=? AND status='running'", now+leaseSecs, now, id, gen)
				if hbErr == nil {
					if n, _ := res.RowsAffected(); n == 0 {
						taskCancel()
						return
					}
				}
			}
		}
	}()

	result, err := a.analyzeWithProgress(taskCtx, body, func(p AnalysisProgress) {
		a.setProgress(id, p)
	})
	close(hbStop)
	<-hbDone

	if a.ctx.Err() != nil {
		// Gracefully release the claimed lease back to pending on shutdown without burning an attempt.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = a.db.ExecContext(cleanupCtx, "UPDATE items SET status='pending',attempt=CASE WHEN attempt>0 THEN attempt-1 ELSE 0 END,due=0 WHERE id=? AND generation=? AND status='running'", id, gen)
		return nil
	}
	if taskCtx.Err() != nil {
		// Explicitly cancelled or superseded by another mutation; leave DB state intact.
		return nil
	}
	if err != nil {
		errMsg := "分析失败，请检查模型配置或稍后重试"
		retryable := true
		var partial *Analysis
		var errProg *AnalysisProgress
		var ae *analysisError
		if errors.As(err, &ae) {
			if ae.msg != "" {
				errMsg = ae.msg
			}
			retryable = ae.retryable
			partial = ae.partial
			errProg = ae.progress
		}
		state := "pending"
		if !retryable || attempt >= 4 {
			state = "failed"
		}
		nextDue := time.Now().Unix() + (5 << (attempt - 1))
		if state == "failed" {
			nextDue = 0
		}
		now := time.Now().Unix()
		// Preserve existing valid stored result; otherwise save partial valid chunk result if available.
		if !hasValidStoredSummary(prevResult) {
			if partial != nil {
				if rawPartial, mErr := json.Marshal(partial); mErr == nil {
					_, err = a.db.Exec("UPDATE items SET status=?,error=?,result=?,due=?,updated_at=? WHERE id=? AND generation=?", state, errMsg, string(rawPartial), nextDue, now, id, gen)
					return err
				}
			} else if errProg != nil {
				if rawMeta, mErr := json.Marshal(Analysis{Tags: []string{}, Points: []string{}, Meta: errProg}); mErr == nil {
					_, err = a.db.Exec("UPDATE items SET status=?,error=?,result=?,due=?,updated_at=? WHERE id=? AND generation=?", state, errMsg, string(rawMeta), nextDue, now, id, gen)
					return err
				}
			}
		}
		_, err = a.db.Exec("UPDATE items SET status=?,error=?,due=?,updated_at=? WHERE id=? AND generation=?", state, errMsg, nextDue, now, id, gen)
		return err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = a.db.Exec("UPDATE items SET status='completed',error='',result=?,updated_at=? WHERE id=? AND generation=?", string(raw), time.Now().Unix(), id, gen)
	return err
}
