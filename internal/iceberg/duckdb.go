package iceberg

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudshelf/internal/appdir"
	"cloudshelf/internal/model"
	"cloudshelf/internal/proxy"
)

// QueryResult 是 SQL 查询结果（所有值转为字符串，便于前端统一渲染表格）。
type QueryResult struct {
	Columns   []string
	Rows      [][]string
	RowCount  int
	Truncated bool
	ElapsedMs int64
}

var duckVersionRe = regexp.MustCompile(`v?(\d+\.\d+\.\d+)`)

func duckDBBinary() (string, error) {
	if p := strings.TrimSpace(os.Getenv("CLOUDSHELF_DUCKDB")); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("CLOUDSHELF_DUCKDB 指向的文件不存在: %s", p)
	}
	if p, err := exec.LookPath("duckdb"); err == nil {
		return p, nil
	}
	return "", errors.New("未找到 DuckDB CLI：请安装 duckdb 并加入 PATH（或设置环境变量 CLOUDSHELF_DUCKDB）")
}

func duckDBVersion(ctx context.Context, bin string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("执行 duckdb -version 失败: %s", strings.TrimSpace(string(out)))
	}
	m := duckVersionRe.FindStringSubmatch(string(out))
	if len(m) < 2 {
		return "", fmt.Errorf("无法识别 DuckDB 版本: %s", strings.TrimSpace(string(out)))
	}
	return m[1], nil
}

func extensionPlatform() string {
	return runtime.GOOS + "_" + runtime.GOARCH
}

var extMu sync.Mutex

// ensureExtensions 检查并下载 DuckDB iceberg 扩展及其依赖到应用数据目录。
// 使用 Go HTTP 客户端下载（遵循软件的代理设置），避免 DuckDB 自身不识别代理/HTTP 仓库的问题。
func ensureExtensions(ctx context.Context) (string, error) {
	extMu.Lock()
	defer extMu.Unlock()

	bin, err := duckDBBinary()
	if err != nil {
		return "", err
	}
	ver, err := duckDBVersion(ctx, bin)
	if err != nil {
		return "", err
	}
	dir, err := appdir.Dir()
	if err != nil {
		return "", err
	}
	extRoot := filepath.Join(dir, "duckdb_ext")
	platform := extensionPlatform()
	versionDir := "v" + ver
	targetDir := filepath.Join(extRoot, versionDir, platform)
	if err := os.MkdirAll(targetDir, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"iceberg", "httpfs", "avro"} {
		target := filepath.Join(targetDir, name+".duckdb_extension")
		if st, err := os.Stat(target); err == nil && st.Size() > 0 {
			continue
		}
		u := fmt.Sprintf("https://extensions.duckdb.org/%s/%s/%s.duckdb_extension.gz", versionDir, platform, name)
		if err := downloadExtension(ctx, u, target); err != nil {
			return "", fmt.Errorf("下载 DuckDB 扩展 %s 失败: %w", name, err)
		}
	}
	return extRoot, nil
}

func downloadExtension(ctx context.Context, rawURL, target string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := proxy.RawClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d (%s)", resp.StatusCode, rawURL)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, gz); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func sqlIdent(s string) string {
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

func escapeSQLString(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// buildScript 生成 DuckDB 执行脚本：配置扩展目录、加载扩展、创建 OAuth2 secret、附加 warehouse。
func buildScript(a *model.Account, warehouses []Warehouse, body string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	extRoot, err := ensureExtensions(ctx)
	if err != nil {
		return "", err
	}
	catalog, err := catalogEndpoint(a)
	if err != nil {
		return "", err
	}
	scope := strings.TrimSpace(a.OAuth2Scope)
	if scope == "" {
		scope = "lakekeeper"
	}
	var b strings.Builder
	b.WriteString("SET extension_directory=" + sqlString(filepath.ToSlash(extRoot)) + ";\n")
	b.WriteString("LOAD iceberg;\nLOAD httpfs;\nLOAD avro;\n")
	b.WriteString("CREATE SECRET cs_iceberg (\n")
	b.WriteString("  TYPE iceberg,\n")
	b.WriteString("  CLIENT_ID " + sqlString(strings.TrimSpace(a.ClientID)) + ",\n")
	b.WriteString("  CLIENT_SECRET " + sqlString(a.ClientSecret) + ",\n")
	b.WriteString("  OAUTH2_SCOPE " + sqlString(scope) + ",\n")
	b.WriteString("  OAUTH2_SERVER_URI " + sqlString(strings.TrimSpace(a.OAuth2ServerURI)) + "\n")
	b.WriteString(");\n")
	for _, w := range warehouses {
		b.WriteString("ATTACH " + sqlString(w.Key) + " AS " + sqlIdent(w.Alias) +
			" (TYPE iceberg, ENDPOINT " + sqlString(catalog) + ", SECRET 'cs_iceberg');\n")
	}
	b.WriteString(body)
	return b.String(), nil
}

func runDuckDB(ctx context.Context, script string) ([]byte, error) {
	bin, err := duckDBBinary()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "-json", ":memory:")
	cmd.Stdin = strings.NewReader(script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

func parseDuckDBJSON(out []byte) ([]string, [][]string, error) {
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var last json.RawMessage
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, nil, fmt.Errorf("解析 DuckDB 输出失败: %w", err)
		}
		last = raw
	}
	if len(bytes.TrimSpace(last)) == 0 {
		return nil, nil, nil
	}
	return parseRows(last)
}

func parseRows(raw []byte) ([]string, [][]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, nil, errors.New("DuckDB 输出不是 JSON 数组")
	}
	var cols []string
	var rows [][]string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		if delim, ok := tok.(json.Delim); !ok || delim != '{' {
			var skipped any
			if err := dec.Decode(&skipped); err != nil {
				return nil, nil, err
			}
			continue
		}
		var order []string
		vals := map[string]string{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			key, _ := kt.(string)
			var val any
			if err := dec.Decode(&val); err != nil {
				return nil, nil, err
			}
			order = append(order, key)
			vals[key] = formatJSONValue(val)
		}
		// 消费对象结束 '}'
		if _, err := dec.Token(); err != nil {
			return nil, nil, err
		}
		if cols == nil {
			cols = order
		}
		row := make([]string, len(cols))
		for i, c := range cols {
			row[i] = vals[c]
		}
		rows = append(rows, row)
	}
	return cols, rows, nil
}

func formatJSONValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

// execution 执行脚本并解析结果，自动把查询结果裁剪到 limit 行。
func execution(a *model.Account, warehouses []Warehouse, body string, limit int, started time.Time) (QueryResult, error) {
	script, err := buildScript(a, warehouses, body)
	if err != nil {
		return QueryResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := runDuckDB(ctx, script)
	if err != nil {
		return QueryResult{}, err
	}
	cols, rows, err := parseDuckDBJSON(out)
	if err != nil {
		return QueryResult{}, err
	}
	res := QueryResult{Columns: cols, Rows: rows, RowCount: len(rows), ElapsedMs: time.Since(started).Milliseconds()}
	if limit > 0 && len(rows) > limit {
		res.Rows = rows[:limit]
		res.RowCount = limit
		res.Truncated = true
	}
	if res.Rows == nil {
		res.Rows = [][]string{}
	}
	if res.Columns == nil {
		res.Columns = []string{}
	}
	return res, nil
}

// PreviewTable 预览指定数据集的前 limit 行（固定以 w 为 catalog 别名附加 warehouse）。
func PreviewTable(a *model.Account, warehouseKey string, namespace []string, tableName string, limit int) (QueryResult, error) {
	started := time.Now()
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	wh := Warehouse{Key: warehouseKey, Alias: "w"}
	parts := make([]string, 0, len(namespace)+2)
	parts = append(parts, sqlIdent("w"))
	for _, p := range namespace {
		parts = append(parts, sqlIdent(p))
	}
	parts = append(parts, sqlIdent(tableName))
	body := "SELECT * FROM " + strings.Join(parts, ".") + " LIMIT " + strconv.Itoa(limit+1) + ";\n"
	return execution(a, []Warehouse{wh}, body, limit, started)
}

// RunSQL 仅附加所选 warehouse（以安全别名为名），执行用户输入的单条 SQL。
// 只附加一个 warehouse 可避免几十个 warehouse 同时拉取元数据导致查询过慢。
func RunSQL(a *model.Account, warehouseKey, sql string, limit int) (QueryResult, error) {
	started := time.Now()
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	if strings.TrimSpace(warehouseKey) == "" {
		return QueryResult{}, errors.New("请选择要查询的 warehouse")
	}
	list, err := ListWarehouses(a)
	if err != nil {
		return QueryResult{}, err
	}
	var selected *Warehouse
	for i := range list {
		if list[i].Key == warehouseKey {
			selected = &list[i]
			break
		}
	}
	if selected == nil {
		return QueryResult{}, fmt.Errorf("未找到 warehouse: %s", warehouseKey)
	}
	warehouses := []Warehouse{*selected}
	q := strings.TrimSpace(sql)
	q = strings.TrimRight(q, "; \t\r\n")
	if q == "" {
		return QueryResult{}, errors.New("SQL 不能为空")
	}
	lower := strings.ToLower(q)
	isSelect := strings.HasPrefix(lower, "select") || strings.HasPrefix(lower, "with") ||
		strings.HasPrefix(lower, "from") || strings.HasPrefix(lower, "values") || strings.HasPrefix(lower, "table")
	var body string
	if isSelect {
		body = "SELECT * FROM (\n" + q + "\n) AS _cloudshelf_q LIMIT " + strconv.Itoa(limit+1) + ";\n"
	} else {
		body = q + ";\n"
	}
	return execution(a, warehouses, body, limit, started)
}
