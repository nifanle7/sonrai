// Package norm 提供统一的字符串归一化（BRS-04 CJK 友好搜索）。
// 小写 + 去括号别名 + 去标点空白 + 繁简归一，供扫描入库与搜索查询共用。
package norm

import "strings"

var replace = strings.NewReplacer(
	" ", "", "-", "", "_", "", "'", "", "　", "", ".", "", "·", "", "(", "", ")", "", "（", "", "）", "",
	"蕭", "萧", "倫", "伦", "這", "这", "個", "个", "時", "时", "風", "风", "書", "书",
	"發", "发", "見", "见", "聽", "听", "類", "类", "藍", "蓝", "髮", "发", "風", "风",
	"專", "专", "輯", "辑", "樂", "乐", "聲", "声", "調", "调", "節", "节", "與", "与",
	"萬", "万", "點", "点", "數", "数", "學", "学", "國", "国", "圓", "圆", "圖", "图",
)

// Key 返回用于搜索匹配的归一化键。
func Key(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	// 去括号别名（如 "11月的蕭邦 (November's Chopin)" → "11月的蕭邦"）
	if i := strings.IndexAny(s, "(（"); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	return replace.Replace(s)
}

// Like 生成用于 SQL LIKE 的归一化模式（%key%）。
func Like(s string) string { return "%" + Key(s) + "%" }

// t2s 与 s2t 为常见繁简映射（覆盖曲库常见用字）。
var t2s = strings.NewReplacer(
	"蕭", "萧", "倫", "伦", "這", "这", "個", "个", "時", "时", "風", "风", "書", "书",
	"發", "发", "見", "见", "聽", "听", "類", "类", "藍", "蓝", "髮", "发", "專", "专",
	"輯", "辑", "樂", "乐", "聲", "声", "調", "调", "節", "节", "與", "与", "萬", "万",
	"點", "点", "數", "数", "學", "学", "國", "国", "圓", "圆", "圖", "图",
)
var s2t = strings.NewReplacer(
	"萧", "蕭", "伦", "倫", "这", "這", "个", "個", "时", "時", "风", "風", "书", "書",
	"发", "發", "见", "見", "听", "聽", "类", "類", "蓝", "藍", "专", "專", "辑", "輯",
	"乐", "樂", "声", "聲", "调", "調", "节", "節", "与", "與", "万", "萬", "点", "點",
	"数", "數", "学", "學", "国", "國", "圆", "圓", "图", "圖",
)

// Variants 返回查询词的多种写法（原词/简体/繁体/去空格标点），用于兼容未归一化的旧库。
func Variants(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(s)
	add(t2s.Replace(s))
	add(s2t.Replace(s))
	add(Key(s))
	add(t2s.Replace(Key(s)))
	return out
}
