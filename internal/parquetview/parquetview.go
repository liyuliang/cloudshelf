// Package parquetview 读取本地 .parquet 文件用于只读预览。
// 只返回表头与一页行数据（字符串化），不加载整个文件到内存。
package parquetview

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	pq "github.com/parquet-go/parquet-go"
)

// 单页最大行数，避免一次渲染过多 DOM 节点。
const maxLimit = 1000

// 单个单元格最大显示长度（按 rune 计）。
const maxCellRunes = 500

// Table 是一页预览数据：表头、已格式化的行、文件总行数。
type Table struct {
	Headers []string
	Rows    [][]string
	Total   int64
}

// Read 打开 path，跳转到 offset 行，读取至多 limit 行。
func Read(path string, offset, limit int64) (tbl *Table, err error) {
	// parquet-go 在遇到不支持的 schema 时可能 panic，这里兜底转成错误。
	defer func() {
		if r := recover(); r != nil {
			tbl = nil
			err = fmt.Errorf("解析 parquet 失败: %v", r)
		}
	}()

	if limit <= 0 {
		limit = 100
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// 先校验文件尾标识，把 parquet-go 的晦涩报错换成可操作的提示：
	// 截断/仍在写入的文件只有文件头 PAR1，缺少文件尾 PAR1（其后方是 schema/元数据）。
	if info.Size() < 8 {
		return nil, fmt.Errorf("不是有效的 Parquet 文件：文件太小（%d 字节）", info.Size())
	}
	var tail [8]byte
	if _, err := f.ReadAt(tail[:], info.Size()-8); err != nil {
		return nil, err
	}
	if magic := string(tail[4:8]); magic != "PAR1" && magic != "PARE" {
		return nil, fmt.Errorf("不是完整的 Parquet 文件：文件尾缺少 PAR1 标识，" +
			"文件可能仍在写入、已被截断或并非 Parquet 格式")
	}
	file, err := pq.OpenFile(f, info.Size())
	if err != nil {
		return nil, err
	}

	schema := file.Schema()
	fields := schema.Fields()
	headers := make([]string, len(fields))
	for i, fld := range fields {
		headers[i] = fld.Name()
	}

	total := file.NumRows()
	if offset >= total {
		return &Table{Headers: headers, Rows: [][]string{}, Total: total}, nil
	}

	// map 目标类型无法自动推导 schema，显式传入文件 schema。
	reader := pq.NewGenericReader[map[string]any](file, schema)
	defer reader.Close()
	if offset > 0 {
		if err := reader.SeekToRow(offset); err != nil {
			return nil, err
		}
	}

	buf := make([]map[string]any, limit)
	for i := range buf {
		buf[i] = map[string]any{}
	}
	n, err := reader.Read(buf)
	if err != nil && err != io.EOF {
		return nil, err
	}
	buf = buf[:n]

	rows := make([][]string, 0, n)
	for _, m := range buf {
		row := make([]string, len(headers))
		for i, h := range headers {
			row[i] = formatValue(m[h])
		}
		rows = append(rows, row)
	}
	return &Table{Headers: headers, Rows: rows, Total: total}, nil
}

func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return truncate(x)
	case []byte:
		return truncate(string(x))
	case time.Time:
		if x.IsZero() {
			return ""
		}
		return x.Format("2006-01-02 15:04:05")
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x)
	case map[string]any, []any:
		if b, err := json.Marshal(x); err == nil {
			return truncate(string(b))
		}
		return truncate(fmt.Sprint(x))
	default:
		return truncate(fmt.Sprint(v))
	}
}

func truncate(s string) string {
	runes := []rune(s)
	if len(runes) <= maxCellRunes {
		return s
	}
	return string(runes[:maxCellRunes]) + "…"
}
