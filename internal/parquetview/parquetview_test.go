package parquetview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pq "github.com/parquet-go/parquet-go"
)

type testRow struct {
	ID    int64
	Name  string
	Score float64
}

func writeSample(t *testing.T, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.parquet")
	rows := make([]testRow, n)
	for i := range rows {
		rows[i] = testRow{ID: int64(i), Name: fmt.Sprintf("name-%d", i), Score: float64(i) / 2}
	}
	if err := pq.WriteFile(path, rows); err != nil {
		t.Fatalf("write parquet: %v", err)
	}
	return path
}

func TestReadPaging(t *testing.T) {
	path := writeSample(t, 250)

	first, err := Read(path, 0, 100)
	if err != nil {
		t.Fatalf("read first page: %v", err)
	}
	if got, want := first.Headers, []string{"ID", "Name", "Score"}; !equal(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
	if first.Total != 250 {
		t.Fatalf("total = %d, want 250", first.Total)
	}
	if len(first.Rows) != 100 {
		t.Fatalf("rows = %d, want 100", len(first.Rows))
	}
	if first.Rows[0][0] != "0" || first.Rows[0][1] != "name-0" {
		t.Fatalf("first row = %v", first.Rows[0])
	}

	last, err := Read(path, 200, 100)
	if err != nil {
		t.Fatalf("read last page: %v", err)
	}
	if len(last.Rows) != 50 {
		t.Fatalf("last page rows = %d, want 50", len(last.Rows))
	}
	if last.Rows[0][0] != "200" {
		t.Fatalf("last page first id = %s, want 200", last.Rows[0][0])
	}

	empty, err := Read(path, 1000, 100)
	if err != nil {
		t.Fatalf("read past end: %v", err)
	}
	if len(empty.Rows) != 0 {
		t.Fatalf("past-end rows = %d, want 0", len(empty.Rows))
	}
}

// TestReadTruncated 断言缺少文件尾 PAR1 的截断文件返回可操作的提示，而非底层库的晦涩报错。
func TestReadTruncated(t *testing.T) {
	full, err := os.ReadFile(writeSample(t, 10))
	if err != nil {
		t.Fatal(err)
	}
	// 只保留文件头 MAGIC + 部分数据，去掉包含 schema 的文件尾。
	path := filepath.Join(t.TempDir(), "truncated.parquet")
	if err := os.WriteFile(path, full[:len(full)/2], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, 0, 100); err == nil {
		t.Fatal("截断文件竟然读取成功")
	} else if !strings.Contains(err.Error(), "文件尾缺少 PAR1") {
		t.Fatalf("错误信息不清晰: %v", err)
	}
}

func TestQueryAndDistinctValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "filter.parquet")
	rows := []testRow{
		{ID: 1, Name: "alpha", Score: 10},
		{ID: 2, Name: "beta", Score: 20},
		{ID: 3, Name: "alpha", Score: 30},
		{ID: 4, Name: "gamma", Score: 20},
		{ID: 5, Name: "", Score: 20},
	}
	if err := pq.WriteFile(path, rows); err != nil {
		t.Fatalf("write parquet: %v", err)
	}

	// 按 Name 精确多选过滤（alpha + 空值）
	tbl, err := Query(path, 0, 10, []ColumnFilter{
		{Column: "Name", UseValues: true, Values: []string{"alpha", ""}},
	})
	if err != nil {
		t.Fatalf("query by values: %v", err)
	}
	if tbl.Total != 3 || tbl.FileTotal != 5 {
		t.Fatalf("total/fileTotal = %d/%d, want 3/5", tbl.Total, tbl.FileTotal)
	}
	if len(tbl.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(tbl.Rows))
	}

	// 多列组合过滤 + 分页
	tbl2, err := Query(path, 1, 1, []ColumnFilter{
		{Column: "Score", UseValues: true, Values: []string{"20"}},
		{Column: "Name", Text: "A"}, // 大小写不敏感匹配 beta, gamma
	})
	if err != nil {
		t.Fatalf("query multi-col: %v", err)
	}
	if tbl2.Total != 2 || len(tbl2.Rows) != 1 || tbl2.Rows[0][1] != "gamma" {
		t.Fatalf("unexpected multi-col result: total=%d rows=%v", tbl2.Total, tbl2.Rows)
	}

	// DistinctValues 应排除当前列自身过滤，但保留其他列过滤
	dv, err := DistinctValues(path, "Name", []ColumnFilter{
		{Column: "Name", UseValues: true, Values: []string{"alpha"}},
		{Column: "Score", UseValues: true, Values: []string{"20"}},
	}, "", 100)
	if err != nil {
		t.Fatalf("distinct values: %v", err)
	}
	// Score == 20 的行中 Name 有 "", "beta", "gamma"（空串排在最前）
	if !equal(dv.Values, []string{"", "beta", "gamma"}) {
		t.Fatalf("distinct values = %v, want [\"\" beta gamma]", dv.Values)
	}
	if dv.Truncated || dv.TotalRows != 3 {
		t.Fatalf("truncated=%v totalRows=%d", dv.Truncated, dv.TotalRows)
	}

	// DistinctValues 支持关键字搜索与数量截断
	dvSearch, err := DistinctValues(path, "Name", nil, "amm", 1)
	if err != nil {
		t.Fatalf("distinct search: %v", err)
	}
	if !equal(dvSearch.Values, []string{"gamma"}) || dvSearch.Truncated {
		t.Fatalf("distinct search = %+v", dvSearch)
	}
}

func TestCSVQueryAndDistinctValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.csv")
	// 含 UTF-8 BOM、空单元格、缺列行
	content := "\uFEFFID,Name,Score\n1,alpha,10\n2,beta,20\n3,alpha\n4,,20\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write csv: %v", err)
	}

	tbl, err := Query(path, 0, 10, nil)
	if err != nil {
		t.Fatalf("read csv: %v", err)
	}
	if !equal(tbl.Headers, []string{"ID", "Name", "Score"}) {
		t.Fatalf("csv headers = %v (BOM stripped?)", tbl.Headers)
	}
	if tbl.Total != 4 || tbl.FileTotal != 4 {
		t.Fatalf("csv total/fileTotal = %d/%d, want 4/4", tbl.Total, tbl.FileTotal)
	}
	if tbl.Rows[2][2] != "" {
		t.Fatalf("short row padding = %q, want empty", tbl.Rows[2][2])
	}

	filtered, err := Query(path, 0, 10, []ColumnFilter{
		{Column: "Score", UseValues: true, Values: []string{"20"}},
	})
	if err != nil {
		t.Fatalf("query csv: %v", err)
	}
	if filtered.Total != 2 || filtered.FileTotal != 4 {
		t.Fatalf("filtered total/fileTotal = %d/%d, want 2/4", filtered.Total, filtered.FileTotal)
	}

	dv, err := DistinctValues(path, "Name", []ColumnFilter{
		{Column: "Score", UseValues: true, Values: []string{"20"}},
	}, "", 100)
	if err != nil {
		t.Fatalf("distinct csv: %v", err)
	}
	if !equal(dv.Values, []string{"", "beta"}) {
		t.Fatalf("distinct csv values = %v, want [\"\" beta]", dv.Values)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
