package subsonic

// Subsonic 默认响应格式是 XML（f 参数缺省时为 xml）。
// 本文件按 Subsonic XSD 约定把响应序列化为 XML：
//   - 标量字段写成 XML 属性（status/version/id/name/...）
//   - 复合字段（对象/数组）写成子元素
//   - 根元素带 xmlns 命名空间
// 音流（Musiver）等使用 XSD 生成解析器的客户端只认这种格式。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// marshalSubsonicXML 将 {"subsonic-response": {...}} 转为 Subsonic 风格 XML。
func marshalSubsonicXML(v any) ([]byte, error) {
	// 先统一经 JSON 往返，得到纯 map[string]any / []any / 基本类型树。
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>` + "\n")
	for k, val := range tree {
		writeXMLElement(&buf, k, val, true)
	}
	return buf.Bytes(), nil
}

// writeXMLElement 写一个元素。
// 标量 → XML 属性；map → 子元素（其标量字段作为该元素的属性）；slice → 逐项写同名元素。
func writeXMLElement(b *bytes.Buffer, key string, val any, isRoot bool) {
	switch v := val.(type) {
	case nil:
		b.WriteString("<" + key + "/>")
	case []any:
		for _, item := range v {
			writeXMLElement(b, key, item, isRoot)
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// null 值（如空切片的 JSON null）不输出为属性，避免出现 album="<nil>"；
		// 但空数组要输出成空元素（客户端按子元素存在与否判断列表）。
		for _, k := range keys {
			if v[k] == nil {
				delete(v, k)
			} else if arr, ok := v[k].([]any); ok && arr == nil {
				v[k] = []any{} // nil 切片 → 空数组
			}
		}
		keys = keys[:0]
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// #text（标量）作为元素文本内容，不作为属性。
		text, hasText := v["#text"]
		if hasText && !isScalar(text) {
			hasText = false
		}
		attrs, children := 0, 0
		for _, k := range keys {
			if k == "#text" {
				continue
			} else if isScalar(v[k]) {
				attrs++
			} else {
				children++
			}
		}
		b.WriteString("<" + key)
		if isRoot {
			b.WriteString(` xmlns="http://subsonic.org/restapi"`)
		}
		for _, k := range keys {
			if k == "#text" {
				continue
			} else if isScalar(v[k]) {
				b.WriteString(" " + k + `="` + escapeXMLAttr(numericString(v[k])) + `"`)
			}
		}
		if attrs == 0 && children == 0 && !hasText {
			b.WriteString("/>")
			return
		}
		b.WriteString(">")
		if hasText {
			b.WriteString(escapeXMLText(numericString(text)))
		}
		for _, k := range keys {
			if k != "#text" && !isScalar(v[k]) {
				writeXMLElement(b, k, v[k], false)
			}
		}
		b.WriteString("</" + key + ">")
	default:
		// 顶层的裸标量：写成元素文本（实际响应中不会出现）。
		b.WriteString("<" + key + ">" + escapeXMLText(numericString(val)) + "</" + key + ">")
	}
}

func isScalar(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	default:
		return true
	}
}

// numericString 把 JSON 数字转为紧凑字符串（避免 float64 的科学计数法）。
func numericString(v any) string {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return strconv.FormatInt(int64(n), 10)
		}
		return strconv.FormatFloat(n, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(n)
	default:
		return fmt.Sprint(v)
	}
}

// escapeXMLAttr 转义 XML 属性值，含换行/制表符等控制字符。
func escapeXMLAttr(s string) string {
	var out strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		case '"':
			out.WriteString("&quot;")
		case '\'':
			out.WriteString("&apos;")
		case '\n':
			out.WriteString("&#10;")
		case '\r':
			out.WriteString("&#13;")
		case '\t':
			out.WriteString("&#9;")
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func escapeXMLText(s string) string { return escapeXMLAttr(s) }

// normalizeJSONText 递归把 #text 键转为 value（OpenSubsonic JSON 规范）。
func normalizeJSONText(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "#text" {
				out["value"] = val
			} else {
				out[k] = normalizeJSONText(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeJSONText(val)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeJSONText(val)
		}
		return out
	default:
		return v
	}
}

// wantsXML 按 Subsonic 规范判断客户端期望的格式：f=json/jsonp 返回 JSON，其余（含缺省）返回 XML。
func wantsXML(format string) bool {
	f := strings.ToLower(strings.TrimSpace(format))
	return f != "json" && f != "jsonp"
}
