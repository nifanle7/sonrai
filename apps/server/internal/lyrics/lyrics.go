// Package lyrics 解析与匹配 LRC（LIB-11 / LYR-01）。
// 支持：普通时间戳 [mm:ss.xx]、一行多时间戳、元数据标签（[ti:] [ar:] [al:] [by:]）、
// 增强逐字 <mm:ss.xx>（解析为行内分词，滚动渲染可用 offset 对齐）。
// 影子表校正（LYR-02）：offset 由服务端叠加，绝不写回用户文件。
package lyrics

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Line struct {
	StartMs int64  `json:"startMs"`
	Text    string `json:"text"`
	Words   []Word `json:"words,omitempty"` // 逐字（可选）
}

type Word struct {
	StartMs int64  `json:"startMs"`
	Text    string `json:"text"`
}

type Lyrics struct {
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	Lang   string `json:"lang,omitempty"`
	Offset int64  `json:"offsetMs"`
	Lines  []Line `json:"lines"`
	Plain  string `json:"plain,omitempty"` // 无时间戳时的纯文本（LYR-01 退化）
	Synced bool   `json:"synced"`
}

var (
	tsRe   = regexp.MustCompile(`\[(\d{1,2}):(\d{2})(?:[.:](\d{1,3}))?\]`)
	metaRe = regexp.MustCompile(`^\[(ti|ar|al|by|lang|offset):([^\]]*)\]`)
	wordRe = regexp.MustCompile(`<(\d{1,2}):(\d{2})(?:[.:](\d{1,3}))?>`)
	durRe  = regexp.MustCompile(`^\[duration:\d+\]`)
)

// Parse LRC 文本 → 结构化歌词。
func Parse(src string) *Lyrics {
	out := &Lyrics{}
	var plain []string
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if durRe.MatchString(line) {
			continue
		}
		if m := metaRe.FindStringSubmatch(line); m != nil {
			switch m[1] {
			case "ti":
				out.Title = strings.TrimSpace(m[2])
			case "ar":
				out.Artist = strings.TrimSpace(m[2])
			case "al":
				out.Album = strings.TrimSpace(m[2])
			case "by":
				out.Lang = "" // 制作人忽略
			case "offset":
				n, _ := strconv.ParseInt(strings.TrimSpace(m[2]), 10, 64)
				out.Offset = n // ms，正数歌词提前
			}
			continue
		}
		stamps := tsRe.FindAllStringSubmatchIndex(line, -1)
		if len(stamps) == 0 {
			plain = append(plain, line)
			continue
		}
		text := line[stamps[len(stamps)-1][1]:]
		text = strings.TrimSpace(text)
		var words []Word
		if wordRe.MatchString(text) {
			words = parseWords(text)
			text = wordRe.ReplaceAllString(text, "")
			text = strings.TrimSpace(text)
		}
		for _, s := range stamps {
			mm, _ := strconv.Atoi(line[s[2]:s[3]])
			ss, _ := strconv.Atoi(line[s[4]:s[5]])
			ms := int64(0)
			if s[6] > 0 {
				frac := line[s[6]:s[7]]
				// 2 位=厘秒，3 位=毫秒
				if len(frac) == 2 {
					n, _ := strconv.Atoi(frac)
					ms = int64(n * 10)
				} else {
					n, _ := strconv.Atoi(frac)
					ms = int64(n)
				}
			}
			out.Lines = append(out.Lines, Line{StartMs: int64(mm*60+ss)*1000 + ms, Text: text, Words: words})
			out.Synced = true
		}
	}
	if !out.Synced {
		out.Plain = strings.Join(plain, "\n")
	}
	sort.SliceStable(out.Lines, func(i, j int) bool { return out.Lines[i].StartMs < out.Lines[j].StartMs })
	return out
}

func parseWords(text string) []Word {
	var words []Word
	locs := wordRe.FindAllStringSubmatchIndex(text, -1)
	for i, loc := range locs {
		mm, _ := strconv.Atoi(text[loc[2]:loc[3]])
		ss, _ := strconv.Atoi(text[loc[4]:loc[5]])
		ms := int64(0)
		if loc[6] >= 0 {
			frac := text[loc[6]:loc[7]]
			if len(frac) == 2 {
				n, _ := strconv.Atoi(frac)
				ms = int64(n * 10)
			} else {
				n, _ := strconv.Atoi(frac)
				ms = int64(n)
			}
		}
		wordStart := loc[1] // 匹配结束 = 词文本开始
		wordEnd := len(text)
		if i+1 < len(locs) {
			wordEnd = locs[i+1][0]
		}
		w := strings.TrimSpace(text[wordStart:wordEnd])
		if w == "" {
			continue
		}
		words = append(words, Word{StartMs: int64(mm*60+ss)*1000 + ms, Text: w})
	}
	return words
}

// IndexAt 当前毫秒处应高亮的行（二分）。返回 -1 表示无。
func (l *Lyrics) IndexAt(ms int64) int {
	if l == nil || !l.Synced || len(l.Lines) == 0 {
		return -1
	}
	ms -= l.Offset
	i := sort.Search(len(l.Lines), func(i int) bool { return l.Lines[i].StartMs > ms }) - 1
	return i
}

// Shift 整体偏移校正（LYR-02：±200ms 步进），只影响影子数据。
func (l *Lyrics) Shift(deltaMs int64) { l.Offset += deltaMs }
