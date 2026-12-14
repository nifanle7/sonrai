package httpapi

import (
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"sonrai/internal/model"
)

// progressBatcher 进度批量合并写（ABD-16：均摊 < 5 ms）。
// 同一 (user, collection) 在窗口内只保留最新一条，避免 10 秒 × 并发用户打爆 SQLite（§12）。
type progressBatcher struct {
	db     *sql.DB
	log    *slog.Logger
	window time.Duration

	mu     sync.Mutex
	pend   map[batchKey]*model.Progress
	wg     sync.WaitGroup
	done   chan struct{}
	closed bool
}

type batchKey struct {
	userID, collectionID int64
}

func newProgressBatcher(db *sql.DB, log *slog.Logger, window time.Duration) *progressBatcher {
	if window <= 0 {
		window = 2 * time.Second
	}
	return &progressBatcher{db: db, log: log, window: window, pend: map[batchKey]*model.Progress{}, done: make(chan struct{})}
}

func (b *progressBatcher) Start() {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		t := time.NewTicker(b.window)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				b.flush()
			case <-b.done:
				b.flush()
				return
			}
		}
	}()
}

// Enqueue 覆盖式入队（最新位置胜出）。
func (b *progressBatcher) Enqueue(p *model.Progress) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	cp := *p
	b.pend[batchKey{p.UserID, p.CollectionID}] = &cp
}

func (b *progressBatcher) flush() {
	b.mu.Lock()
	if len(b.pend) == 0 {
		b.mu.Unlock()
		return
	}
	items := b.pend
	b.pend = map[batchKey]*model.Progress{}
	b.mu.Unlock()

	tx, err := b.db.Begin()
	if err != nil {
		b.log.Warn("进度批量写开启事务失败", "err", err)
		return
	}
	defer tx.Rollback()
	var n int
	for _, p := range items {
		if _, err := model.SaveProgress(tx, p, false); err != nil { //nolint:sqlclosecheck
			b.log.Warn("进度写入失败", "user", p.UserID, "collection", p.CollectionID, "err", err)
			continue
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		b.log.Warn("进度批量提交失败", "err", err)
		return
	}
	if n > 0 {
		b.log.Debug("进度批量写入", "rows", n)
	}
}

// Close 刷盘并停止（优雅退出，避免进度丢失——进度丢失类 issue 目标为 0，§11）。
func (b *progressBatcher) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.mu.Unlock()
	close(b.done)
	b.wg.Wait()
}
