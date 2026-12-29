package iceberg

import (
	"os"
	"strings"
	"testing"

	"cloudshelf/internal/model"
)

func liveAccount(t *testing.T) *model.Account {
	t.Helper()
	if os.Getenv("ICEBERG_TEST_CLIENT_ID") == "" {
		t.Skip("ICEBERG_TEST_* not set")
	}
	return &model.Account{
		Provider:        "iceberg",
		Endpoint:        os.Getenv("ICEBERG_TEST_ENDPOINT"),
		OAuth2ServerURI: os.Getenv("ICEBERG_TEST_OAUTH_URI"),
		ClientID:        os.Getenv("ICEBERG_TEST_CLIENT_ID"),
		ClientSecret:    os.Getenv("ICEBERG_TEST_CLIENT_SECRET"),
		OAuth2Scope:     os.Getenv("ICEBERG_TEST_SCOPE"),
	}
}

func TestLiveIceberg(t *testing.T) {
	a := liveAccount(t)
	whs, err := ListWarehouses(a)
	if err != nil {
		t.Fatalf("ListWarehouses: %v", err)
	}
	if len(whs) == 0 {
		t.Fatal("no warehouses")
	}
	var target Warehouse
	for _, w := range whs {
		t.Logf("warehouse: %s key=%s alias=%s project=%s", w.Name, w.Key, w.Alias, w.ProjectName)
		if w.Name == "demo-01-staging" || target.Key == "" {
			if target.Key == "" || w.Name == "demo-01-staging" {
				target = w
			}
		}
	}
	ns, err := ListNamespaces(a, target.Key)
	if err != nil {
		t.Fatalf("ListNamespaces: %v", err)
	}
	if len(ns) == 0 {
		t.Fatal("no namespaces")
	}
	var nsParts []string
	for _, n := range ns {
		t.Logf("namespace: %s", n.Name)
		if n.Name == "report" || nsParts == nil {
			if nsParts == nil || n.Name == "report" {
				nsParts = n.Parts
			}
		}
	}
	tables, err := ListTables(a, target.Key, nsParts)
	if err != nil {
		t.Fatalf("ListTables: %v", err)
	}
	if len(tables) == 0 {
		t.Fatal("no tables")
	}
	t.Logf("tables in %s: %d", strings.Join(nsParts, "."), len(tables))
	detail, err := GetTable(a, target.Key, nsParts, "PRIMARY")
	if err != nil {
		t.Fatalf("GetTable: %v", err)
	}
	t.Logf("PRIMARY columns: %d", len(detail.Columns))
	if len(detail.Columns) == 0 {
		t.Fatal("no columns")
	}
	preview, err := PreviewTable(a, target.Key, nsParts, "PRIMARY", 5)
	if err != nil {
		t.Fatalf("PreviewTable: %v", err)
	}
	t.Logf("preview rows=%d cols=%v elapsed=%dms", preview.RowCount, preview.Columns, preview.ElapsedMs)
	alias := target.Alias
	sql := "select distinct aux_subject_id from \"" + alias + "\".report.\"PRIMARY\" where SUCOUTRY in ('CHN')"
	res, err := RunSQL(a, target.Key, sql, 100)
	if err != nil {
		t.Fatalf("RunSQL: %v", err)
	}
	t.Logf("RunSQL rows=%d cols=%v truncated=%v elapsed=%dms", res.RowCount, res.Columns, res.Truncated, res.ElapsedMs)
	if res.RowCount == 0 {
		t.Fatal("query returned 0 rows")
	}
}
