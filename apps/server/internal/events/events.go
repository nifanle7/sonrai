// Package events 提供服务端事件总线：SSE 流（API-03）+ Webhook 投递（P1 基础）。
// 事件源：扫描完成 / 播放开始 / 会话变化 / 书完读（book_finished）。
package events

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

type Event struct {
	Type   string         `json:"type"`
	At     int64          `json:"at"`
	UserID int64          `json:"userId,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
}

type Hub struct {
	mu      sync.Mutex
	conns   map[chan Event]bool
	log     *slog.Logger
	db      *sql.DB
	client  *http.Client
	history []Event // 最近 N 条（调试/诊断用）
}

func NewHub(database *sql.DB, log *slog.Logger) *Hub {
	return &Hub{
		conns:  map[chan Event]bool{},
		log:    log,
		db:     database,
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

// Publish 广播事件：给所有 SSE 订阅者 + 匹配的 webhook。
func (h *Hub) Publish(ev Event) {
	if ev.At == 0 {
		ev.At = time.Now().Unix()
	}
	h.mu.Lock()
	h.history = append(h.history, ev)
	if len(h.history) > 100 {
		h.history = h.history[len(h.history)-100:]
	}
	chans := make([]chan Event, 0, len(h.conns))
	for c := range h.conns {
		chans = append(chans, c)
	}
	h.mu.Unlock()
	for _, c := range chans {
		select {
		case c <- ev:
		default: // 客户端太慢：丢事件而非阻塞总线（SSE 允许丢非关键帧）
		}
	}
	go h.fireWebhooks(ev)
}

func (h *Hub) fireWebhooks(ev Event) {
	rows, err := h.db.Query(`SELECT url, events FROM webhooks`)
	if err != nil {
		return
	}
	defer rows.Close()
	type wh struct {
		url    string
		events []string
	}
	var list []wh
	for rows.Next() {
		var w wh
		var raw string
		if rows.Scan(&w.url, &raw) == nil {
			_ = json.Unmarshal([]byte(raw), &w.events)
			list = append(list, w)
		}
	}
	rows.Close()
	for _, w := range list {
		if !matchAny(w.events, ev.Type) {
			continue
		}
		b, _ := json.Marshal(ev)
		req, err := http.NewRequest(http.MethodPost, w.url, bytes.NewReader(b))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "sonrai-webhook/0.1")
		resp, err := h.client.Do(req)
		if err != nil {
			h.log.Warn("webhook 投递失败", "url", w.url, "event", ev.Type, "err", err)
			continue
		}
		_ = resp.Body.Close()
	}
}

func matchAny(patterns []string, typ string) bool {
	for _, p := range patterns {
		if p == "*" || p == typ {
			return true
		}
	}
	return false
}

// ServeSSE GET /api/v1/events：text/event-stream（API-03）。
func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch := make(chan Event, 32)
	h.mu.Lock()
	h.conns[ch] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.conns, ch)
		h.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 首帧：hello（客户端可校验连接）
	_ = writeSSE(w, flusher, Event{Type: "hello", At: time.Now().Unix()})

	ticker := time.NewTicker(25 * time.Second) // keepalive 注释帧，防代理断连
	defer ticker.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-ch:
			if err := writeSSE(w, flusher, ev); err != nil {
				return
			}
		}
	}
}

func writeSSE(w http.ResponseWriter, f http.Flusher, ev Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	if _, err := w.Write([]byte("\n\n")); err != nil {
		return err
	}
	f.Flush()
	return nil
}

// History 最近事件（诊断）。
func (h *Hub) History() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Event, len(h.history))
	copy(out, h.history)
	return out
}

// Webhook CRUD（管理员，API-03 P1）。
func (h *Hub) AddWebhook(url string, events []string) (int64, error) {
	if len(events) == 0 {
		events = []string{"*"}
	}
	b, _ := json.Marshal(events)
	res, err := h.db.Exec(`INSERT INTO webhooks(url,events,created_at) VALUES(?,?,?)`, url, string(b), time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (h *Hub) ListWebhooks() ([]map[string]any, error) {
	rows, err := h.db.Query(`SELECT id,url,events,created_at FROM webhooks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id int64
		var url, raw string
		var at int64
		if rows.Scan(&id, &url, &raw, &at) == nil {
			var evs []string
			_ = json.Unmarshal([]byte(raw), &evs)
			out = append(out, map[string]any{"id": id, "url": url, "events": evs, "createdAt": at})
		}
	}
	return out, nil
}

func (h *Hub) DeleteWebhook(id int64) error {
	_, err := h.db.Exec(`DELETE FROM webhooks WHERE id=?`, id)
	return err
}
