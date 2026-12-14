// Package watcher 实现 LIB-02 文件系统事件监听与 DEP-14 轮询降级。
//
// 策略：
//  1. 探测库根挂载类型（/proc/mounts 最长前缀匹配）；local/tmpfs/ext4/apfs → 事件模式，
//     nfs/smb/cifs/fuse/9p → 直接轮询模式（收不到 inotify）。
//  2. 事件模式：fsnotify 递归 watch 库内目录；事件先进 debounce 桶（默认 15s 静默窗口），
//     同库多次事件合并成一次 incremental 扫描 —— 有声书目录一次落整本数十个文件，
//     避免扫描风暴（DEP-14）。
//  3. 兜底心跳：事件模式运行 3 分钟后若从未收到过事件且轮询开关开着，
//     仍以 PollInterval 定时增量扫（NAS bind-mount 穿透场景）。
//  4. 当前模式经 Status() 暴露给设置页（DEP-14：说明当前处于哪种模式）。
package watcher

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"sonrai/internal/config"
	"sonrai/internal/model"
	"sonrai/internal/scanner"
)

type Mode string

const (
	ModeEvent  Mode = "event"  // inotify/fsnotify 生效
	ModePoll   Mode = "poll"   // 轮询降级（远端挂载或事件不可用）
	ModeStatic Mode = "static" // 仅启动/手动扫描
)

type libState struct {
	lib       model.Library
	mode      Mode
	mount     string
	dirty     map[string]time.Time // debounce 桶：path → 最近事件时间
	lastFire  time.Time
	lastEvent time.Time
	watcher   *fsnotify.Watcher
	paths     map[string]bool // 已 watch 的目录（增删目录时补齐）
}

type Manager struct {
	db  *sql.DB
	cfg *config.Config
	log *slog.Logger
	sc  *scanner.Scanner

	mu     sync.Mutex
	states map[int64]*libState
	notify chan struct{} // 唤醒 debounce 循环
	cancel context.CancelFunc
	ctx    context.Context
}

func libID_of(l model.Library) int64 { return l.ID }

func New(database *sql.DB, cfg *config.Config, log *slog.Logger, sc *scanner.Scanner) *Manager {
	return &Manager{
		db: database, cfg: cfg, log: log, sc: sc,
		states: map[int64]*libState{},
		notify: make(chan struct{}, 1),
	}
}

// Start 启动监听（幂等）。ctx 取消时全部停止。
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.ctx = ctx
	m.mu.Unlock()

	m.SyncLibraries()
	go m.debounceLoop(ctx)
	go m.heartbeatLoop(ctx)
}

func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	for _, st := range m.states {
		if st.watcher != nil {
			_ = st.watcher.Close()
			st.watcher = nil
		}
	}
}

// Status 返回每库监听模式（设置页展示，DEP-14）。
func (m *Manager) Status() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []map[string]any
	for _, st := range m.states {
		out = append(out, map[string]any{
			"libraryId": st.lib.ID,
			"name":      st.lib.Name,
			"mode":      string(st.mode),
			"mount":     st.mount,
			"lastEvent": st.lastEvent.Unix(),
			"lastScan":  st.lastFire.Unix(),
			"pollEvery": m.cfg.PollInterval.String(),
		})
	}
	return out
}

// SyncAndScan 同步库集合并对从未扫描过的库触发首次全量扫描（向导后立即生效：
// 监听 + 首扫都归 watcher，避免与 httpapi/periodicScan 双开扫描）。
func (m *Manager) SyncAndScan() {
	libs, err := model.ListLibraries(m.db)
	if err != nil {
		return
	}
	m.mu.Lock()
	existing := map[int64]bool{}
	for id := range m.states {
		existing[id] = true
	}
	m.mu.Unlock()
	for _, l := range libs {
		if !existing[l.ID] {
			m.addLibrary(l)
		}
		if l.LastScanAt == 0 {
			// 用 goroutine + 去重：同一库并发请求只扫一次（dirty 标记天然合并）
			go func(lib model.Library) {
				if m.sc.IsScanning(lib.ID) {
					return
				}
				m.sc.ScanLibrary(lib, "full")
			}(l)
		}
	}
}

// SyncLibraries 对齐库集合（向导/设置页新增库后调用；心跳也会兜底调用）。
func (m *Manager) SyncLibraries() {
	libs, err := model.ListLibraries(m.db)
	if err != nil {
		return
	}
	m.mu.Lock()
	existing := map[int64]bool{}
	for id := range m.states {
		existing[id] = true
	}
	m.mu.Unlock()
	for _, l := range libs {
		if !existing[l.ID] {
			m.addLibrary(l)
		}
	}
	// 库被删除 → 停对应 watcher
	m.mu.Lock()
	for id, st := range m.states {
		seen := false
		for _, l := range libs {
			if l.ID == id {
				seen = true
				st.lib = l // 路径可能改名
				break
			}
		}
		if !seen {
			if st.watcher != nil {
				_ = st.watcher.Close()
			}
			delete(m.states, id)
		}
	}
	m.mu.Unlock()
}

// addLibrary 建立库监听；挂载类型决定初始模式。
func (m *Manager) addLibrary(l model.Library) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.states[l.ID]; ok {
		return
	}
	mt := mountTypeOf(l.Path)
	mode := ModeEvent
	if !localMount(mt) {
		mode = ModePoll
	}
	st := &libState{lib: l, mode: mode, mount: mt, dirty: map[string]time.Time{}, paths: map[string]bool{}}
	if mode == ModeEvent {
		if w, err := fsnotify.NewWatcher(); err == nil {
			st.watcher = w
			m.walkAddLocked(st)
			if m.ctx != nil {
				go m.consume(m.ctx, libID_of(l), w)
			}
		} else {
			st.mode = ModePoll
			m.log.Warn("fsnotify 不可用，降级轮询", "library", l.Name, "err", err)
		}
	}
	m.states[l.ID] = st
	m.log.Info("监听就绪", "library", l.Name, "mount", mt, "mode", string(st.mode))
}

// walkAddLocked 递归登记目录 watch（上限防 inotify 配额打爆）。
const maxWatchedDirs = 512

func (m *Manager) walkAddLocked(st *libState) {
	if st.watcher == nil {
		return
	}
	count := len(st.paths)
	_ = filepath.WalkDir(st.lib.Path, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		base := d.Name()
		if p != st.lib.Path && (strings.HasPrefix(base, ".") || base == "@eaDir" || base == "#recycle") {
			return filepath.SkipDir
		}
		if st.paths[p] || count >= maxWatchedDirs {
			return nil
		}
		if err := st.watcher.Add(p); err == nil {
			st.paths[p] = true
			count++
		}
		return nil
	})
}

// consume 单一 watcher 的事件流（避免多消费者分裂事件）。
func (m *Manager) consume(ctx context.Context, libID int64, w *fsnotify.Watcher) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			m.markDirty(libID, ev)
		case <-w.Errors:
			return
		}
	}
}

func (m *Manager) markDirty(libID int64, ev fsnotify.Event) {
	if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
		return
	}
	m.mu.Lock()
	st := m.states[libID]
	if st == nil {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	st.dirty[ev.Name] = now
	st.lastEvent = now
	// 新建目录 → 补 watch
	if ev.Op.Has(fsnotify.Create) {
		if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
			m.walkAddLocked(st)
		}
	}
	m.mu.Unlock()
	// 唤醒 debounce
	select {
	case m.notify <- struct{}{}:
	default:
	}
}

// debounceLoop：静默窗口（默认 15s）后合并触发一次 incremental 扫描（DEP-14 批量合并）。
func (m *Manager) debounceLoop(ctx context.Context) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	window := m.cfg.WatchDebounce
	if window <= 0 {
		window = 15 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-m.notify:
		}
		now := time.Now()
		type fire struct{ lib model.Library }
		var fires []fire
		m.mu.Lock()
		for _, st := range m.states {
			if st.mode != ModeEvent || len(st.dirty) == 0 {
				continue
			}
			oldest := now
			for _, ts := range st.dirty {
				if ts.Before(oldest) {
					oldest = ts
				}
			}
			if now.Sub(oldest) >= window {
				n := len(st.dirty)
				st.dirty = map[string]time.Time{}
				st.lastFire = now
				fires = append(fires, fire{st.lib})
				m.log.Info("事件合并触发扫描", "library", st.lib.Name, "events", n)
			}
		}
		m.mu.Unlock()
		for _, f := range fires {
			go m.sc.ScanLibrary(f.lib, "incremental")
		}
	}
}

// heartbeatLoop：轮询模式库按 PollInterval 定时增量（DEP-14/09）；
// 事件模式若长时间无事件也做低频兜底（×4 间隔）。
func (m *Manager) heartbeatLoop(ctx context.Context) {
	iv := m.cfg.PollInterval
	if iv <= 0 {
		iv = 5 * time.Minute
	}
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		m.SyncLibraries()
		now := time.Now()
		type job struct {
			lib model.Library
			why string
		}
		var jobs []job
		m.mu.Lock()
		for _, st := range m.states {
			switch st.mode {
			case ModePoll:
				jobs = append(jobs, job{st.lib, "轮询降级（" + st.mount + " 挂载收不到事件）"})
			case ModeEvent:
				// 事件模式兜底：长时间（≥4×轮询周期）无事件且从未扫描过近期变更
				if now.Sub(st.lastEvent) >= 4*iv {
					jobs = append(jobs, job{st.lib, "事件模式低频兜底"})
				}
			}
		}
		m.mu.Unlock()
		for _, j := range jobs {
			go func(l model.Library, why string) {
				m.log.Debug("定时增量扫描", "library", l.Name, "reason", why)
				m.sc.ScanLibrary(l, "incremental")
				m.mu.Lock()
				if st := m.states[l.ID]; st != nil {
					st.lastFire = time.Now()
				}
				m.mu.Unlock()
			}(j.lib, j.why)
		}
	}
}

// ---------- 挂载类型探测（DEP-14 / 与 doctor 共享） ----------

func localMount(mt string) bool {
	switch {
	case mt == "local", mt == "":
		return true
	case strings.HasPrefix(mt, "ext4"), strings.HasPrefix(mt, "btrfs"), strings.HasPrefix(mt, "xfs"),
		strings.HasPrefix(mt, "zfs"), strings.HasPrefix(mt, "apfs"), strings.HasPrefix(mt, "tmpfs"),
		strings.HasPrefix(mt, "overlay"):
		return true
	default:
		return false // nfs / nfs4 / cifs / smbfs / fuse.* / 9p / virtiofs → 事件不可靠
	}
}

func mountTypeOf(path string) string {
	if runtime.GOOS != "linux" {
		return "local" // macOS/开发环境：本地盘支持 fsevents
	}
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return "unknown"
	}
	best, bestLen := "local", 0
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		mnt := f[1]
		if (path == mnt || strings.HasPrefix(path, mnt+"/")) && len(mnt) > bestLen {
			best, bestLen = f[2], len(mnt)
		}
	}
	return best
}
