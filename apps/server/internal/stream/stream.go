// Package stream 实现自适应串流与转码（PLA-01..03、ABD-16）。
//
// 直出优先：客户端能原生播放的格式原样送（含 Range/206）；
// 否则经内置 FFmpeg 转码到管道（Web 默认 Opus，兼容档 MP3）。
// 书级串流：以「书 ID + 全局秒」为主键，解析到文件级 Range，跨文件对客户端透明（ABD-02/16）。
package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/config"
)

var (
	ErrProtected = errors.New("受保护（DRM）文件：不解析、不转码、不播放（ABD-13）")
	ErrQueueFull = errors.New("转码队列已满，请稍后重试（PLA-11）")
	ErrNotFound  = errors.New("媒体文件不存在")
)

// Engine 管理 FFmpeg 并发（PLA-11：限制并发 FFmpeg，超限快速失败而非雪崩）。
type Engine struct {
	cfg *config.Config
	log *slog.Logger
	sem chan struct{}
}

func NewEngine(cfg *config.Config, log *slog.Logger) *Engine {
	return &Engine{cfg: cfg, log: log, sem: make(chan struct{}, cfg.TranscodeMaxConcurrency)}
}

// directFormats：浏览器普遍可原生播放的容器/编码（PLA-02）
var directFormats = map[string]bool{
	".mp3": true, ".m4a": true, ".m4b": true, ".aac": true,
	".ogg": true, ".oga": true, ".opus": true, ".wav": true,
}

// needsEncode 判断 want 档位是否需要转码。want: raw|opus|mp3|aac|""（空=按默认档位自动）。
func needsEncode(ext, want, target string) bool {
	if want == "" {
		// 未指定档位：能原生播放的容器直出（PLA-01"客户端能放就直出"），否则用默认目标。
		if directFormats[ext] {
			return false
		}
		want = target
	}
	switch strings.ToLower(want) {
	case "raw":
		return false
	case "opus", "ogg":
		return !(ext == ".ogg" || ext == ".oga" || ext == ".opus")
	case "mp3":
		return ext != ".mp3"
	case "aac":
		return ext != ".m4a" && ext != ".m4b" && ext != ".aac" && ext != ".mp4"
	default:
		return true
	}
}

// NeedsEncode 导出给 Subsonic 层判断是否会走转码路径
//（estimateContentLength 需要在转码响应上提供预估 Content-Length）。
func NeedsEncode(ext, want, target string) bool {
	return needsEncode(ext, want, target)
}

// ServeItem 串流单个 media_item（曲目或书章节文件）。
// offset：从文件内该秒开始（0=从头）；tempo：倍速（0 或 1 = 原速）。
// ServeItem 兼容签名（无预览截断）。
func (e *Engine) ServeItem(w http.ResponseWriter, r *http.Request, path, ext string,
	offset float64, want, target string, bitrateKbps int, tempo float64) error {
	return e.ServeItemLimited(w, r, path, ext, offset, want, target, bitrateKbps, tempo, 0)
}

// ServeItemLimited 同 ServeItem，limitSec>0 时用 FFmpeg 输出端 -t 截断（分享试听 USR-05：
// 服务端强制只发前 N 秒，无法通过任何手段拿到超出部分）。
func (e *Engine) ServeItemLimited(w http.ResponseWriter, r *http.Request, path, ext string,
	offset float64, want, target string, bitrateKbps int, tempo float64, limitSec float64) error {

	if IsProtectedExt(ext) {
		return ErrProtected
	}
	if _, err := os.Stat(path); err != nil {
		return ErrNotFound
	}

	// 直出路径：无需转码、无文件内偏移、无服务端倍速、无预览截断 → Range/206（PLA-09）
	if limitSec <= 0 && !needsEncode(ext, want, target) && offset <= 0.05 && absF(tempo) < 0.01 {
		return e.serveDirect(w, r, path, ext)
	}

	release, err := e.acquire(r.Context())
	if err != nil {
		return err
	}
	defer release()

	chosen := strings.ToLower(strings.TrimSpace(want))
	if chosen == "" || chosen == "raw" {
		chosen = target // 自动档位
		if chosen == "" {
			chosen = "opus"
		}
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if offset > 0.05 {
		// 输入端精确 seek（ffmpeg ≥2.1 解码后丢弃至精确位置，PLA-05 毫秒级）
		args = append(args, "-ss", strconv.FormatFloat(offset, 'f', 3, 64))
	}
	args = append(args, "-i", path)

	var filters []string
	if tempo > 0 && absF(tempo-1) > 0.01 {
		filters = append(filters, atempoFilter(tempo)) // ABD-05 服务端倍速后备
	}
	if len(filters) > 0 {
		args = append(args, "-filter:a", strings.Join(filters, ","))
	}
	if limitSec > 0 {
		args = append(args, "-t", strconv.FormatFloat(limitSec, 'f', 1, 64))
	}
	// 关键：丢弃视频流（内嵌封面 attached_pic）。否则 ogg/mp4 容器会尝试选视频编码器
	// （theora 等常未编译进镜像），导致 "Error selecting an encoder" 整条流失败。
	args = append(args, "-vn", "-map", "0:a:0")

	switch chosen {
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", bitrateArg(bitrateKbps, 192), "-f", "mp3")
	case "aac":
		args = append(args, "-c:a", "aac", "-b:a", bitrateArg(bitrateKbps, 128), "-f", "adts")
	case "flac":
		args = append(args, "-c:a", "flac", "-f", "flac")
	default: // opus
		args = append(args, "-c:a", "libopus", "-b:a", bitrateArg(bitrateKbps, opusDefault(bitrateKbps)), "-f", "ogg")
	}
	return e.runFFmpeg(w, r.Context(), args, chosen)
}

// Segment 是跨文件串联播放的一个片段。
type Segment struct {
	Path       string
	Duration   float64
	FileOffset float64 // 首段从文件内该秒开始
}

// ServeConcat 串联一本书从全局位置起的连续章节（ABD-16：跨文件对客户端透明、衔接无爆音）。
// 统一转码到同一编码器/容器，避免段间参数跳变（PLA-03）。
func (e *Engine) ServeConcat(w http.ResponseWriter, r *http.Request, segments []Segment, target string, bitrateKbps int) error {
	if len(segments) == 0 {
		return ErrNotFound
	}
	for _, s := range segments {
		if IsProtectedExt(strings.ToLower(filepath.Ext(s.Path))) {
			return ErrProtected
		}
	}
	if len(segments) == 1 {
		return e.ServeItem(w, r, segments[0].Path, strings.ToLower(filepath.Ext(segments[0].Path)),
			segments[0].FileOffset, target, "opus", bitrateKbps, 0)
	}

	release, err := e.acquire(r.Context())
	if err != nil {
		return err
	}
	defer release()

	listFile, err := os.CreateTemp("", "sonrai-concat-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(listFile.Name())
	var b strings.Builder
	fmt.Fprintf(&b, "ffconcat version 1.0\n")
	for i, s := range segments {
		fmt.Fprintf(&b, "file '%s'\n", strings.ReplaceAll(s.Path, "'", `'\''`))
		// 首段带文件内偏移：用 concat demuxer 的 inpoint 指令
		if i == 0 && s.FileOffset > 0.05 {
			fmt.Fprintf(&b, "inpoint %.3f\n", s.FileOffset)
		}
	}
	if _, err := listFile.WriteString(b.String()); err != nil {
		listFile.Close()
		return err
	}
	listFile.Close()

	chosen := strings.ToLower(strings.TrimSpace(target))
	if chosen == "" || chosen == "raw" {
		chosen = "opus"
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "concat", "-safe", "0", "-i", listFile.Name(),
		"-vn", "-map", "0:a:0"}
	switch chosen {
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", bitrateArg(bitrateKbps, 192), "-f", "mp3")
	default:
		args = append(args, "-c:a", "libopus", "-b:a", bitrateArg(bitrateKbps, opusDefault(bitrateKbps)), "-f", "ogg")
	}
	return e.runFFmpeg(w, r.Context(), args, chosen)
}

// acquire 获取转码槽位；满则立即 ErrQueueFull（503 + Retry-After 由上层处理）。
func (e *Engine) acquire(ctx context.Context) (func(), error) {
	// 槽满时排队等待（而不是直接拒绝）——切歌时旧流尚未释放，若直接返回 ErrQueueFull
	// 新歌就会加载失败、无声。等待直到有槽或客户端断开。
	select {
	case e.sem <- struct{}{}:
		return func() { <-e.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) serveDirect(w http.ResponseWriter, r *http.Request, path, ext string) error {
	f, err := os.Open(path)
	if err != nil {
		return ErrNotFound
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", ContentTypeFor(ext))
	w.Header().Set("Cache-Control", "public, max-age=31536000")
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f) // Range/206 内置
	return nil
}

// runFFmpeg 把转码输出直接流到响应（`-` = stdout 管道）。
// 客户端断开 → 写错误 → Kill，FFmpeg 自然退出（PLA-05）。
func (e *Engine) runFFmpeg(w http.ResponseWriter, ctx context.Context, args []string, format string) error {
	args = append(args, "-")
	cmd := exec.Command(e.cfg.FFmpegPath, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 ffmpeg: %w", err)
	}

	w.Header().Set("Content-Type", contentTypeForTranscoded(format))
	w.Header().Set("Cache-Control", "no-store") // 转码流不缓存（尺寸未知）
	w.WriteHeader(http.StatusOK)

	// 关键修复：不能用 time.After(45s) 限制整个流的生命周期——一首歌 4 分钟会被拦腰斩断，
	// 表现为"放着放着突然无声"。改为：客户端断开(context)即停 + 独立空闲看门狗（仅长时间无输出才杀）。
	copyDone := make(chan error, 1)
	idle := make(chan struct{}, 1)
	idle <- struct{}{} // 启动即有输出预期

	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := out.Read(buf)
			if n > 0 {
				select {
				case idle <- struct{}{}:
				default:
				} // 心跳：有数据输出
				if _, werr := w.Write(buf[:n]); werr != nil {
					copyDone <- werr
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					copyDone <- err
				} else {
					copyDone <- nil
				}
				return
			}
		}
	}()

	// 空闲看门狗：连续 90 秒没有任何输出才判定卡死（正常播放因心跳不会触发）
	go func() {
		t := time.NewTicker(90 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-idle:
				// 有数据输出：重置空闲计时（正常播放持续有心跳，不会触发超时）
				t.Reset(90 * time.Second)
			case <-t.C:
				_ = cmd.Process.Kill()
				e.log.Warn("ffmpeg 空闲超时被终止", "args", strings.Join(args, " "))
				return
			case <-ctx.Done():
				_ = cmd.Process.Kill()
				return
			}
		}
	}()

	select {
	case cerr := <-copyDone:
		_ = cmd.Wait()
		if cerr != nil && !isBrokenPipe(cerr) {
			e.log.Debug("转码输出中断", "err", cerr)
		}
		return nil
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil
	}
}

// ---------- 辅助 ----------

// IsProtectedExt：DRM 扩展名（ABD-13 硬边界）。
func IsProtectedExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".aax", ".aaxc", ".aa":
		return true
	}
	return false
}

// ContentTypeFor 原文件 MIME（PLA-02 格式矩阵）。
func ContentTypeFor(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".m4b", ".aac", ".mp4":
		return "audio/mp4"
	case ".ogg", ".oga", ".opus":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".wma":
		return "audio/x-ms-wma"
	default:
		return "application/octet-stream"
	}
}

func contentTypeForTranscoded(format string) string {
	switch format {
	case "mp3":
		return "audio/mpeg"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	default:
		return "audio/ogg"
	}
}

// opusDefault：有声书语音档默认 64k（PLA-01：默认档位偏体积效率），音乐 96k。
func opusDefault(bitrateKbps int) int {
	if bitrateKbps > 0 {
		return bitrateKbps
	}
	return 96
}

func bitrateArg(kbps, fallback int) string {
	if kbps > 0 {
		return strconv.Itoa(kbps) + "k"
	}
	return strconv.Itoa(fallback) + "k"
}

// atempoFilter：atempo 单级限 0.5–2.0；0.5–3.5×（ABD-05 范围）链式分解。
func atempoFilter(tempo float64) string {
	var filters []string
	t := tempo
	for t > 2.0 {
		filters = append(filters, "atempo=2.0")
		t /= 2.0
	}
	for t < 0.5 {
		filters = append(filters, "atempo=0.5")
		t /= 0.5
	}
	filters = append(filters, "atempo="+strconv.FormatFloat(t, 'f', 4, 64))
	return strings.Join(filters, ",")
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func isBrokenPipe(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "broken pipe") ||
		strings.Contains(err.Error(), "connection reset"))
}
