// Package parquetview 读取本地 .parquet / .csv 文件用于只读预览。
// 只返回表头与一页行数据（字符串化），不加载整个文件到内存。
package parquetview

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	pq "github.com/parquet-go/parquet-go"
)

// 单页最大行数，避免一次渲染过多 DOM 节点。
const maxLimit = 1000

// 单个单元格最大显示长度（按 rune 计）。
const maxCellRunes = 500

// 默认最大不重复值数量，防止高基数列在筛选下拉框中占用过多内存。
const defaultMaxDistinct = 500

// Table 是一页预览数据：表头、已格式化的行、当前筛选下总行数、文件原始总行数。
type Table struct {
	Headers   []string
	Rows      [][]string
	Total     int64
	FileTotal int64
}

// ColumnFilter 描述单列的筛选条件：
// UseValues 为 true 时按 Values 精确匹配（多选值 OR）；
// Text 非空时按子串不区分大小写包含匹配；
// 两者同时启用时取交集（AND）。
type ColumnFilter struct {
	Column    string   `json:"column"`
	Values    []string `json:"values"`
	UseValues bool     `json:"useValues"`
	Text      string   `json:"text"`
}

// DistinctResult 是某列用于 Excel 风格筛选下拉框的不重复值列表。
type DistinctResult struct {
	Values    []string `json:"values"`
	Truncated bool     `json:"truncated"`
	TotalRows int64    `json:"totalRows"`
}

// Read 打开 path，跳转到 offset 行，读取至多 limit 行。
func Read(path string, offset, limit int64) (*Table, error) {
	return Query(path, offset, limit, nil)
}
// Query 打开 path，按 filters 过滤后，返回第 offset 行起的至多 limit 行。
func Query(path string, offset, limit int64, filters []ColumnFilter) (tbl *Table, err error) {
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

	if isCSVPath(path) {
		return queryCSV(path, offset, limit, filters)
	}

	f, file, headers, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	fileTotal := file.NumRows()
	active := compileFilters(filters, headers, "")

	if len(active) == 0 {
		if offset >= fileTotal {
			return &Table{Headers: headers, Rows: [][]string{}, Total: fileTotal, FileTotal: fileTotal}, nil
		}
		reader := pq.NewGenericReader[map[string]any](file, file.Schema())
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
		rows := make([][]string, 0, n)
		for _, m := range buf[:n] {
			rows = append(rows, formatRow(m, headers))
		}
		return &Table{Headers: headers, Rows: rows, Total: fileTotal, FileTotal: fileTotal}, nil
	}

	reader := pq.NewGenericReader[map[string]any](file, file.Schema())
	defer reader.Close()

	const batchSize = 1024
	buf := make([]map[string]any, batchSize)
	rows := make([][]string, 0, limit)
	var matched int64

	for {
		for i := range buf {
			buf[i] = map[string]any{}
		}
		n, rerr := reader.Read(buf)
		for _, m := range buf[:n] {
			if !matchesFilters(m, active) {
				continue
			}
			if matched >= offset && int64(len(rows)) < limit {
				rows = append(rows, formatRow(m, headers))
			}
			matched++
		}
		if rerr == io.EOF || n == 0 {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}

	return &Table{Headers: headers, Rows: rows, Total: matched, FileTotal: fileTotal}, nil
}

// DistinctValues 收集某列在其余列筛选条件下的不重复值（供 Excel 风格表头筛选下拉框使用）。
func DistinctValues(path, column string, filters []ColumnFilter, search string, maxValues int) (res *DistinctResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = nil
			err = fmt.Errorf("解析 parquet 失败: %v", r)
		}
	}()

	if maxValues <= 0 {
		maxValues = defaultMaxDistinct
	}

	if isCSVPath(path) {
		return distinctCSV(path, column, filters, search, maxValues)
	}

	f, file, headers, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	hasCol := false
	for _, h := range headers {
		if h == column {
			hasCol = true
			break
		}
	}
	if !hasCol {
		return &DistinctResult{Values: []string{}, TotalRows: file.NumRows()}, nil
	}

	// 排除当前列自身的筛选条件，这样用户仍可在下拉框中看到并切换同列的其他值。
	active := compileFilters(filters, headers, column)
	searchLower := strings.ToLower(strings.TrimSpace(search))

	reader := pq.NewGenericReader[map[string]any](file, file.Schema())
	defer reader.Close()

	const batchSize = 1024
	buf := make([]map[string]any, batchSize)
	seen := make(map[string]struct{})
	values := make([]string, 0, 64)
	truncated := false
	var matchedRows int64

	for {
		for i := range buf {
			buf[i] = map[string]any{}
		}
		n, rerr := reader.Read(buf)
		for _, m := range buf[:n] {
			if len(active) > 0 && !matchesFilters(m, active) {
				continue
			}
			matchedRows++
			val := formatValue(m[column])
			if searchLower != "" && !strings.Contains(strings.ToLower(val), searchLower) {
				continue
			}
			if _, ok := seen[val]; ok {
				continue
			}
			if len(values) >= maxValues {
				truncated = true
				continue
			}
			seen[val] = struct{}{}
			values = append(values, val)
		}
		if rerr == io.EOF || n == 0 {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}

	sortDistinctValues(values)

	return &DistinctResult{
		Values:    values,
		Truncated: truncated,
		TotalRows: matchedRows,
	}, nil
}

func openFile(path string) (*os.File, *pq.File, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, nil, err
	}
	// 先校验文件尾标识，把 parquet-go 的晦涩报错换成可操作的提示：
	// 截断/仍在写入的文件只有文件头 PAR1，缺少文件尾 PAR1（其后方是 schema/元数据）。
	if info.Size() < 8 {
		f.Close()
		return nil, nil, nil, fmt.Errorf("不是有效的 Parquet 文件：文件太小（%d 字节）", info.Size())
	}
	var tail [8]byte
	if _, err := f.ReadAt(tail[:], info.Size()-8); err != nil {
		f.Close()
		return nil, nil, nil, err
	}
	if magic := string(tail[4:8]); magic != "PAR1" && magic != "PARE" {
		f.Close()
		return nil, nil, nil, fmt.Errorf("不是完整的 Parquet 文件：文件尾缺少 PAR1 标识，" +
			"文件可能仍在写入、已被截断或并非 Parquet 格式")
	}
	file, err := pq.OpenFile(f, info.Size())
	if err != nil {
		f.Close()
		return nil, nil, nil, err
	}
	fields := file.Schema().Fields()
	headers := make([]string, len(fields))
	for i, fld := range fields {
		headers[i] = fld.Name()
	}
	return f, file, headers, nil
}

type compiledFilter struct {
	column    string
	useValues bool
	values    map[string]struct{}
	textLower string
}

func compileFilters(filters []ColumnFilter, headers []string, excludeCol string) []compiledFilter {
	if len(filters) == 0 {
		return nil
	}
	validCols := make(map[string]struct{}, len(headers))
	for _, h := range headers {
		validCols[h] = struct{}{}
	}
	out := make([]compiledFilter, 0, len(filters))
	for _, fl := range filters {
		if fl.Column == "" || fl.Column == excludeCol {
			continue
		}
		if _, ok := validCols[fl.Column]; !ok {
			continue
		}
		textLower := strings.ToLower(strings.TrimSpace(fl.Text))
		if !fl.UseValues && textLower == "" {
			continue
		}
		cf := compiledFilter{
			column:    fl.Column,
			useValues: fl.UseValues,
			textLower: textLower,
		}
		if fl.UseValues {
			cf.values = make(map[string]struct{}, len(fl.Values))
			for _, v := range fl.Values {
				cf.values[v] = struct{}{}
			}
		}
		out = append(out, cf)
	}
	return out
}

func matchesFilterValue(val string, cf compiledFilter) bool {
	if cf.useValues {
		if _, ok := cf.values[val]; !ok {
			return false
		}
	}
	if cf.textLower != "" && !strings.Contains(strings.ToLower(val), cf.textLower) {
		return false
	}
	return true
}

func matchesFilters(m map[string]any, filters []compiledFilter) bool {
	for _, cf := range filters {
		if !matchesFilterValue(formatValue(m[cf.column]), cf) {
			return false
		}
	}
	return true
}

func isCSVPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".csv")
}

func openCSV(path string) (*os.File, *csv.Reader, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	r := csv.NewReader(f)
	r.LazyQuotes = true
	r.FieldsPerRecord = -1

	headers, err := r.Read()
	if err == io.EOF {
		return f, r, []string{}, nil
	}
	if err != nil {
		f.Close()
		return nil, nil, nil, fmt.Errorf("解析 csv 表头失败: %w", err)
	}
	if len(headers) > 0 {
		// 去除 Excel 等工具导出 CSV 时常见的前导 UTF-8 BOM。
		headers[0] = strings.TrimPrefix(headers[0], "\uFEFF")
	}
	return f, r, headers, nil
}

func resolveFilterIndices(filters []compiledFilter, headers []string) []int {
	if len(filters) == 0 {
		return nil
	}
	idxMap := make(map[string]int, len(headers))
	for i, h := range headers {
		idxMap[h] = i
	}
	indices := make([]int, len(filters))
	for i, cf := range filters {
		if idx, ok := idxMap[cf.column]; ok {
			indices[i] = idx
		} else {
			indices[i] = -1
		}
	}
	return indices
}

func csvCell(rec []string, idx int) string {
	if idx < 0 || idx >= len(rec) {
		return ""
	}
	return truncate(rec[idx])
}

func matchesSliceFilters(rec []string, filters []compiledFilter, indices []int) bool {
	for i, cf := range filters {
		if !matchesFilterValue(csvCell(rec, indices[i]), cf) {
			return false
		}
	}
	return true
}

func queryCSV(path string, offset, limit int64, filters []ColumnFilter) (*Table, error) {
	f, r, headers, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if len(headers) == 0 {
		return &Table{Headers: []string{}, Rows: [][]string{}, Total: 0, FileTotal: 0}, nil
	}

	active := compileFilters(filters, headers, "")
	indices := resolveFilterIndices(active, headers)
	rows := make([][]string, 0, limit)
	var fileTotal, matched int64

	for {
		rec, rerr := r.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("解析 csv 失败: %w", rerr)
		}
		fileTotal++
		if len(active) > 0 && !matchesSliceFilters(rec, active, indices) {
			continue
		}
		if matched >= offset && int64(len(rows)) < limit {
			row := make([]string, len(headers))
			for i := range headers {
				row[i] = csvCell(rec, i)
			}
			rows = append(rows, row)
		}
		matched++
	}

	return &Table{Headers: headers, Rows: rows, Total: matched, FileTotal: fileTotal}, nil
}

func distinctCSV(path, column string, filters []ColumnFilter, search string, maxValues int) (*DistinctResult, error) {
	f, r, headers, err := openCSV(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	colIdx := -1
	for i, h := range headers {
		if h == column {
			colIdx = i
			break
		}
	}
	if colIdx < 0 {
		return &DistinctResult{Values: []string{}, TotalRows: 0}, nil
	}

	active := compileFilters(filters, headers, column)
	indices := resolveFilterIndices(active, headers)
	searchLower := strings.ToLower(strings.TrimSpace(search))

	seen := make(map[string]struct{})
	values := make([]string, 0, 64)
	truncated := false
	var matchedRows int64

	for {
		rec, rerr := r.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("解析 csv 失败: %w", rerr)
		}
		if len(active) > 0 && !matchesSliceFilters(rec, active, indices) {
			continue
		}
		matchedRows++
		val := csvCell(rec, colIdx)
		if searchLower != "" && !strings.Contains(strings.ToLower(val), searchLower) {
			continue
		}
		if _, ok := seen[val]; ok {
			continue
		}
		if len(values) >= maxValues {
			truncated = true
			continue
		}
		seen[val] = struct{}{}
		values = append(values, val)
	}

	sortDistinctValues(values)
	return &DistinctResult{
		Values:    values,
		Truncated: truncated,
		TotalRows: matchedRows,
	}, nil
}

func sortDistinctValues(values []string) {
	sort.Slice(values, func(i, j int) bool {
		if values[i] == "" || values[j] == "" {
			return values[i] == "" && values[j] != ""
		}
		return values[i] < values[j]
	})
}

func formatRow(m map[string]any, headers []string) []string {
	row := make([]string, len(headers))
	for i, h := range headers {
		row[i] = formatValue(m[h])
	}
	return row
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
