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

// EncodeFlatJSON 按传入顺序将键值对格式化为带 2 空格缩进的 UTF-8 平铺 JSON。
func EncodeFlatJSON(items []KeyValue) ([]byte, error) {
	if len(items) == 0 {
		return []byte("{}\n"), nil
	}
	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, item := range items {
		buf.WriteString("  ")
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
		buf.WriteByte('\n')
	}
	buf.WriteString("}\n")
	return buf.Bytes(), nil
}
