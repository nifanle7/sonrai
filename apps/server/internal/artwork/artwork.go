// Package artwork 提供封面缓存管线（LIB-06）：
// 内嵌/目录图 → 缩略图三档缓存（small/medium/large），禁止每请求重读原图。
// M0 使用 image/draw 标准缩放（无 WebP/AVIF 编码依赖，保持纯 Go 交叉编译）。
package artwork

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	_ "image/gif" // 容忍 GIF 封面
)

type Store struct {
	dir       string
	ffmpeg    string
	mu        sync.Mutex // 防同 key 并发重复生成
	extractMu sync.Mutex // 抽帧并发保护（内嵌封面）
}

// NewStore 创建封面缓存；ffmpeg 路径可由调用方设置（内嵌封面抽取用，LIB-06）。
func NewStore(dir, ffmpeg string) *Store {
	_ = os.MkdirAll(dir, 0o755)
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	return &Store{dir: dir, ffmpeg: ffmpeg}
}

// SetFFmpeg 设置 ffmpeg 路径。
func (st *Store) SetFFmpeg(p string) {
	if p != "" {
		st.ffmpeg = p
	}
}

// Get 返回 (data, contentType)。size ∈ {160,400,800}。
func (st *Store) Get(srcPath string, size int) ([]byte, string, error) {
	if size <= 0 {
		size = 800
	}
	key := fmt.Sprintf("%x-%d", hashPath(srcPath), size)
	cached := filepath.Join(st.dir, key+".jpg")
	if data, err := os.ReadFile(cached); err == nil && len(data) > 0 {
		return data, "image/jpeg", nil
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	// 双检：可能在等锁期间已被生成
	if data, err := os.ReadFile(cached); err == nil && len(data) > 0 {
		return data, "image/jpeg", nil
	}

	data, ctype, err := st.generate(srcPath, size, cached)
	if err != nil {
		return nil, "", err
	}
	return data, ctype, nil
}

// extractEmbedded 用 ffmpeg 从音频文件抽取内嵌封面（attached_pic）。
// 结果缓存到 DATA_DIR/artwork/extracted/<hash>-.jpg，避免每请求重跑 ffmpeg（LIB-06）。
func (st *Store) extractEmbedded(srcPath string) (image.Image, error) {
	st.extractMu.Lock()
	defer st.extractMu.Unlock()

	outDir := filepath.Join(st.dir, "extracted")
	_ = os.MkdirAll(outDir, 0o755)
	out := filepath.Join(outDir, fmt.Sprintf("%x.jpg", hashPath(srcPath)))
	if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
		img, _, e := image.Decode(bytes.NewReader(data))
		if e == nil {
			return img, nil
		}
	}
	base := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", srcPath, "-map", "0:v:0", "-frames:v", "1"}
	// 首选：解码并重编码为 MJPEG，兼容 JPEG/WebP 等各类内嵌封面。
	outBytes, err := exec.Command(st.ffmpeg,
		append(append([]string{}, base...), "-c:v", "mjpeg", "-q:v", "2", "-f", "image2", "-")...).Output()
	if err != nil || len(outBytes) == 0 {
		// 回退：流拷贝原始封面帧。精简静态 ffmpeg 可能不含 PNG 解码器，
		// 直接用 -c:v copy 交给 Go 侧解码（image.Decode 支持 PNG/JPEG/GIF）。
		outBytes, err = exec.Command(st.ffmpeg,
			append(append([]string{}, base...), "-c:v", "copy", "-f", "image2pipe", "-")...).Output()
	}
	if err != nil {
		return nil, fmt.Errorf("抽取内嵌封面失败: %w", err)
	}
	if len(outBytes) == 0 {
		return nil, fmt.Errorf("抽取内嵌封面失败: 无输出")
	}
	img, _, err := image.Decode(bytes.NewReader(outBytes))
	if err != nil {
		return nil, fmt.Errorf("解码内嵌封面: %w", err)
	}
	_ = os.WriteFile(out, outBytes, 0o644)
	return img, nil
}

func (st *Store) generate(srcPath string, size int, cachePath string) ([]byte, string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		// 源文件不是图片 → 可能是音频里的内嵌封面（LIB-06），用 ffmpeg 抽 attached_pic。
		img, err = st.extractEmbedded(srcPath)
		if err != nil {
			return nil, "", err
		}
	}
	dst := resize(img, size)

	var buf bytes.Buffer
	// PNG 源保持无损缩略；JPEG 用 82 质量
	if strings.EqualFold(filepath.Ext(srcPath), ".png") {
		if err := png.Encode(&buf, dst); err != nil {
			return nil, "", err
		}
		// PNG 体积大时仍回退 JPEG（封面照片）
		if buf.Len() > 1<<20 {
			buf.Reset()
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
				return nil, "", err
			}
			_ = os.WriteFile(cachePath, buf.Bytes(), 0o644)
			return buf.Bytes(), "image/jpeg", nil
		}
		if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
			pngPath := strings.TrimSuffix(cachePath, ".jpg") + ".png"
			_ = os.WriteFile(pngPath, buf.Bytes(), 0o644)
		}
		return buf.Bytes(), "image/png", nil
	}
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
		_ = os.WriteFile(cachePath, buf.Bytes(), 0o644)
	}
	return buf.Bytes(), "image/jpeg", nil
}

// resize 等比缩放并居中到 size×size 画布（封面统一方形呈现，VIS 书架要求）。
func resize(src image.Image, size int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	scale := float64(size) / float64(maxI(w, h))
	nw, nh := int(float64(w)*scale), int(float64(h)*scale)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	// 背景填充（非方图留边，暗色中性底，契合暗色优先主题 VIS-01）
	fillBackground(dst, color.NRGBA{24, 24, 28, 255})
	// 双线性近似：标准库无高质量缩放，用逐步减半法
	tmp := src
	for tmp.Bounds().Dx() > nw*2 || tmp.Bounds().Dy() > nh*2 {
		tmp = halfScale(tmp)
	}
	offX := (size - nw) / 2
	offY := (size - nh) / 2
	drawCentered(dst, tmp, offX, offY, nw, nh)
	return dst
}

func halfScale(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx()/2, b.Dy()/2
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c0 := src.At(b.Min.X+2*x, b.Min.Y+2*y)
			c1 := src.At(b.Min.X+2*x+1, b.Min.Y+2*y)
			c2 := src.At(b.Min.X+2*x, b.Min.Y+2*y+1)
			c3 := src.At(b.Min.X+2*x+1, b.Min.Y+2*y+1)
			r := (rOf(c0) + rOf(c1) + rOf(c2) + rOf(c3)) / 4
			g := (gOf(c0) + gOf(c1) + gOf(c2) + gOf(c3)) / 4
			bl := (bOf(c0) + bOf(c1) + bOf(c2) + bOf(c3)) / 4
			a := (aOf(c0) + aOf(c1) + aOf(c2) + aOf(c3)) / 4
			dst.Set(x, y, color.NRGBA{uint8(r), uint8(g), uint8(bl), uint8(a)})
		}
	}
	return dst
}

func drawCentered(dst *image.RGBA, src image.Image, offX, offY, w, h int) {
	sb := src.Bounds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx := sb.Min.X + x*sb.Dx()/w
			sy := sb.Min.Y + y*sb.Dy()/h
			dst.Set(offX+x, offY+y, src.At(sx, sy))
		}
	}
}

func hashPath(p string) uint64 {
	// FNV-1a 足够做缓存 key
	var h uint64 = 1469598103934665603
	for i := 0; i < len(p); i++ {
		h ^= uint64(p[i])
		h *= 1099511628211
	}
	return h
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func fillBackground(img *image.RGBA, c color.NRGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.Set(x, y, c)
		}
	}
}

func rOf(c color.Color) int { r, _, _, _ := c.RGBA(); return int(r >> 8) }
func gOf(c color.Color) int { _, g, _, _ := c.RGBA(); return int(g >> 8) }
func bOf(c color.Color) int { _, _, b, _ := c.RGBA(); return int(b >> 8) }
func aOf(c color.Color) int { _, _, _, a := c.RGBA(); return int(a >> 8) }
