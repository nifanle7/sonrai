package scanner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// ProbeResult 是 ffprobe -show_format -show_chapters -show_streams 的归一结果。
type ProbeResult struct {
	Format   ProbeFormat    `json:"format"`
	Streams  []ProbeStream  `json:"streams"`
	Chapters []ProbeChapter `json:"chapters"`
}

// FlexStr 容忍 ffprobe JSON 中字符串/数字/N/A 混合输出。
type FlexStr string

func (f FlexStr) String() string { return string(f) }

type ProbeFormat struct {
	Filename   string            `json:"filename"`
	FormatName string            `json:"format_name"`
	Duration   FlexStr           `json:"duration"`
	BitRate    FlexStr           `json:"bit_rate"`
	Size       FlexStr           `json:"size"`
	Tags       map[string]string `json:"tags"`
	StartTime  FlexStr           `json:"start_time"`
}

func (p ProbeFormat) DurationSec() float64 { return fnum(p.Duration.String()) }
func (p ProbeFormat) BitrateKbps() int     { return int(fnum(p.BitRate.String()) / 1000) }

type ProbeStream struct {
	Index         int               `json:"index"`
	CodecName     string            `json:"codec_name"`
	CodecType     string            `json:"codec_type"`
	SampleRate    FlexStr           `json:"sample_rate"`
	Channels      int               `json:"channels"`
	BitsPerSample int               `json:"bits_per_sample"`
	Duration      FlexStr           `json:"duration"`
	Tags          map[string]string `json:"tags"`
	Disposition   map[string]int    `json:"disposition"`
}

type ProbeChapter struct {
	ID       int               `json:"id"`
	TimeBase FlexStr           `json:"time_base"`
	Start    FlexStr           `json:"start"`
	End      FlexStr           `json:"end"`
	Tags     map[string]string `json:"tags"`
}

// EmbeddedChapter 是归一后的内嵌章节（文件内秒）。
type EmbeddedChapter struct {
	Title    string  `json:"title"`
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
}

func unmarshalChapters(raw string, out *[]EmbeddedChapter) error {
	return json.Unmarshal([]byte(raw), out)
}

// AudioStream 返回主音频流；无音频流返回 nil。
func (pr *ProbeResult) AudioStream() *ProbeStream {
	for i := range pr.Streams {
		if pr.Streams[i].CodecType == "audio" {
			return &pr.Streams[i]
		}
	}
	return nil
}

// HasCoverArt 检测内嵌封面（attached_pic 视频流，LIB-06）。
func (pr *ProbeResult) HasCoverArt() bool {
	for _, s := range pr.Streams {
		if s.CodecType == "video" && s.Disposition["attached_pic"] == 1 {
			return true
		}
	}
	return false
}

// MergedTags 合并容器级与流级标签，键统一小写（LIB-03 保留原始值）。
func (pr *ProbeResult) MergedTags() map[string]string {
	out := map[string]string{}
	for k, v := range pr.Format.Tags {
		out[strings.ToLower(k)] = v
	}
	if a := pr.AudioStream(); a != nil {
		for k, v := range a.Tags {
			out[strings.ToLower(k)] = v
		}
	}
	return out
}

// EmbeddedChapters 把 ffprobe chapters 归一为文件内秒（ABD-02 优先来源）。
func (pr *ProbeResult) EmbeddedChapters() []EmbeddedChapter {
	if len(pr.Chapters) == 0 {
		return nil
	}
	dur := pr.Format.DurationSec()
	out := make([]EmbeddedChapter, 0, len(pr.Chapters))
	for i, c := range pr.Chapters {
		start := ticksToSec(c.Start.String(), c.TimeBase.String())
		var end float64
		if c.End.String() != "" && c.End.String() != "N/A" {
			end = ticksToSec(c.End.String(), c.TimeBase.String())
		}
		if i+1 < len(pr.Chapters) {
			end = ticksToSec(pr.Chapters[i+1].Start.String(), pr.Chapters[i+1].TimeBase.String())
		}
		if end <= start {
			end = dur
		}
		title := c.Tags["title"]
		if title == "" {
			title = fmt.Sprintf("Chapter %d", i+1)
		}
		out = append(out, EmbeddedChapter{Title: strings.TrimSpace(title), StartSec: start, EndSec: end})
	}
	if n := len(out); n > 0 && out[n-1].EndSec <= out[n-1].StartSec {
		out[n-1].EndSec = out[n-1].StartSec + 1
	}
	return out
}

func ticksToSec(v, timeBase string) float64 {
	n := fnum(v)
	parts := strings.SplitN(timeBase, "/", 2)
	if len(parts) == 2 {
		if d := fnum(parts[1]); d != 0 {
			return n / d
		}
	}
	return n
}

// ProbeWith 供 httpapi 等外部包复用 ffprobe 探测。
func ProbeWith(ffprobe, file string) (*ProbeResult, error) {
	p := &execProber{ffprobe: ffprobe}
	return p.Probe(file)
}

// prober 抽象 ffprobe 调用（测试可替换为 fakeProber）。
type prober interface {
	Probe(path string) (*ProbeResult, error)
}

type execProber struct {
	ffprobe string
	mu      sync.Mutex
}

func (p *execProber) Probe(file string) (*ProbeResult, error) {
	args := []string{"-hide_banner", "-loglevel", "error", "-print_format", "json",
		"-show_format", "-show_chapters", "-show_streams", "--", file}
	cmd := exec.Command(p.ffprobe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var pr ProbeResult
	if err := json.Unmarshal(stdout.Bytes(), &pr); err != nil {
		return nil, fmt.Errorf("解析 ffprobe 输出: %w", err)
	}
	return &pr, nil
}

func fnum(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

// UnmarshalJSON 容忍 number、string、"N/A"、null（ffprobe 各版本输出不一致）。
func (f *FlexStr) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch {
	case s == "null" || s == `"N/A"` || s == `""`:
		*f = ""
		return nil
	case s[0] == '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexStr(v)
		return nil
	default:
		*f = FlexStr(s)
		return nil
	}
}
