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
