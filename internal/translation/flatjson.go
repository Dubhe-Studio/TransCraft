package translation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// KeyValue 表示平铺 JSON 语言文件中的单条键值对。
type KeyValue struct {
	Key   string
	Value string
}

// ParseFlatJSON 解析平铺字符串键值 JSON 对象并保持文件中的原始键顺序。
func ParseFlatJSON(raw []byte) ([]KeyValue, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 {
		return nil, errors.New("JSON 内容为空")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("解析 JSON 起始符号失败: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("仅支持顶层为对象的平铺 JSON")
	}

	items := make([]KeyValue, 0)
	seen := make(map[string]int)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("读取 JSON 键失败: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("JSON 对象键必须为字符串")
		}
		valTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("读取键 %q 的值失败: %w", key, err)
		}
		val, ok := valTok.(string)
		if !ok {
			return nil, fmt.Errorf("键 %q 的值必须为字符串", key)
		}
		if idx, exists := seen[key]; exists {
			items[idx].Value = val
		} else {
			seen[key] = len(items)
			items = append(items, KeyValue{Key: key, Value: val})
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("读取 JSON 结束符号失败: %w", err)
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, errors.New("JSON 对象未正常闭合")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("JSON 对象末尾存在多余内容")
	}
	return items, nil
}

func encodeJSONString(buf *bytes.Buffer, s string) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	// Encoder.Encode 会在末尾追加换行符，这里去掉以便自行控制缩进和换行格式
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		buf.Truncate(len(raw) - 1)
	}
	return nil
}

// FlatJSONFormat 描述平铺 JSON 语言文件的缩进、换行符、末尾换行与 UTF-8 BOM 样式。
type FlatJSONFormat struct {
	Indent          string
	LineEnding      string
	TrailingNewline bool
	HasBOM          bool
}

// DefaultFlatJSONFormat 返回默认的 2 空格缩进、LF 换行、带末尾换行且无 BOM 的平铺 JSON 格式配置。
func DefaultFlatJSONFormat() FlatJSONFormat {
	return FlatJSONFormat{
		Indent:          "  ",
		LineEnding:      "\n",
		TrailingNewline: true,
		HasBOM:          false,
	}
}

// DetectFlatJSONFormat 从原始平铺 JSON 字节流中探测缩进、换行符、末尾换行与 UTF-8 BOM 样式。
func DetectFlatJSONFormat(raw []byte) FlatJSONFormat {
	format := DefaultFlatJSONFormat()
	bom := []byte{0xEF, 0xBB, 0xBF}
	content := raw
	if bytes.HasPrefix(content, bom) {
		format.HasBOM = true
		content = bytes.TrimPrefix(content, bom)
	}
	if len(content) == 0 {
		return format
	}
	if bytes.Contains(content, []byte("\r\n")) {
		format.LineEnding = "\r\n"
	} else {
		format.LineEnding = "\n"
	}
	format.TrailingNewline = bytes.HasSuffix(content, []byte("\n"))

	for _, line := range bytes.Split(content, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			continue
		}
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) > 0 && trimmed[0] == '"' {
			indent := string(line[:len(line)-len(trimmed)])
			if indent != "" {
				format.Indent = indent
			}
			break
		}
	}
	return format
}

// EncodeFlatJSONWithFormat 按传入顺序与指定格式将键值对编码为平铺 JSON 字节流。
func EncodeFlatJSONWithFormat(items []KeyValue, format FlatJSONFormat) ([]byte, error) {
	if format.Indent == "" {
		format.Indent = "  "
	}
	if format.LineEnding == "" {
		format.LineEnding = "\n"
	}
	var buf bytes.Buffer
	if format.HasBOM {
		buf.Write([]byte{0xEF, 0xBB, 0xBF})
	}
	if len(items) == 0 {
		buf.WriteString("{}")
		if format.TrailingNewline {
			buf.WriteString(format.LineEnding)
		}
		return buf.Bytes(), nil
	}
	buf.WriteByte('{')
	buf.WriteString(format.LineEnding)
	for i, item := range items {
		buf.WriteString(format.Indent)
		if err := encodeJSONString(&buf, item.Key); err != nil {
			return nil, err
		}
		buf.WriteString(": ")
		if err := encodeJSONString(&buf, item.Value); err != nil {
			return nil, err
		}
		if i < len(items)-1 {
			buf.WriteByte(',')
		}
		buf.WriteString(format.LineEnding)
	}
	buf.WriteByte('}')
	if format.TrailingNewline {
		buf.WriteString(format.LineEnding)
	}
	return buf.Bytes(), nil
}

// EncodeFlatJSON 按传入顺序将键值对格式化为带 2 空格缩进的 UTF-8 平铺 JSON。
func EncodeFlatJSON(items []KeyValue) ([]byte, error) {
	return EncodeFlatJSONWithFormat(items, DefaultFlatJSONFormat())
}
