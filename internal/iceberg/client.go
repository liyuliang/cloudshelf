// Package iceberg 提供 Iceberg / Lakekeeper 数据目录的访问能力：
// 通过 OAuth2 client_credentials 获取令牌后，使用 Lakekeeper 管理 API 列出项目与
// warehouse，使用 Iceberg REST Catalog API 列出 namespace / table / 字段，
// 并通过本机 DuckDB CLI（iceberg 扩展）执行 SQL 查询。
package iceberg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudshelf/internal/model"
	"cloudshelf/internal/proxy"
)

// Warehouse 描述一个 Lakekeeper warehouse。Key 是 DuckDB ATTACH 使用的 warehouse
// 标识（project-id/warehouse-name），Alias 是 SQL 中引用该 catalog 的安全别名。
type Warehouse struct {
	ID          string
	Name        string
	ProjectID   string
	ProjectName string
	Key         string
	Alias       string
	StorageType string
	Status      string
}

type Namespace struct {
	Parts []string
	Name  string
}

type Table struct {
	Namespace     []string
	NamespaceName string
	Name          string
}

type Column struct {
	ID       int
	Name     string
	Type     string
	Required bool
	Doc      string
}

type TableDetail struct {
	NamespaceName string
	Name          string
	Location      string
	Columns       []Column
}

type tokenCacheEntry struct {
	token   string
	expires time.Time
}

var (
	tokenMu    sync.Mutex
	tokenCache = map[string]tokenCacheEntry{}
)

func tokenKey(a *model.Account) string {
	return strings.Join([]string{
		strings.TrimSpace(a.OAuth2ServerURI),
		strings.TrimSpace(a.ClientID),
		a.ClientSecret,
		strings.TrimSpace(a.OAuth2Scope),
	}, "\x00")
}

// GetToken 用 OAuth2 client_credentials 换取 access_token（内存缓存，按到期时间自动刷新）。
func GetToken(a *model.Account) (string, error) {
	server := strings.TrimSpace(a.OAuth2ServerURI)
	if server == "" {
		return "", errors.New("Iceberg: 请填写 OAuth2 Server URI")
	}
	if strings.TrimSpace(a.ClientID) == "" || a.ClientSecret == "" {
		return "", errors.New("Iceberg: 请填写 Client ID 和 Client Secret")
	}
	key := tokenKey(a)
	now := time.Now()
	tokenMu.Lock()
	if e, ok := tokenCache[key]; ok && now.Before(e.expires) {
		tokenMu.Unlock()
		return e.token, nil
	}
	tokenMu.Unlock()

	scope := strings.TrimSpace(a.OAuth2Scope)
	if scope == "" {
		scope = "lakekeeper"
	}
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", strings.TrimSpace(a.ClientID))
	form.Set("client_secret", a.ClientSecret)
	form.Set("scope", scope)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("Iceberg: OAuth2 请求无效: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := proxy.RawClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("Iceberg: OAuth2 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Iceberg: OAuth2 认证失败 (HTTP %d): %s", resp.StatusCode, compactBody(body))
	}
	var payload struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		Error       string          `json:"error"`
		ErrorDesc   string          `json:"error_description"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("Iceberg: OAuth2 响应格式无效: %w", err)
	}
	if payload.AccessToken == "" {
		msg := payload.ErrorDesc
		if msg == "" {
			msg = payload.Error
		}
		if msg == "" {
			msg = compactBody(body)
		}
		return "", fmt.Errorf("Iceberg: OAuth2 未返回 access_token: %s", msg)
	}
	ttl := int64(3600)
	if len(payload.ExpiresIn) > 0 {
		raw := strings.Trim(string(payload.ExpiresIn), "\"")
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			ttl = v
		}
	}
	// 提前 60 秒过期，避免临界时刻拿到刚失效的令牌。
	if ttl > 120 {
		ttl -= 60
	}
	tokenMu.Lock()
	tokenCache[key] = tokenCacheEntry{token: payload.AccessToken, expires: now.Add(time.Duration(ttl) * time.Second)}
	tokenMu.Unlock()
	return payload.AccessToken, nil
}

func compactBody(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

func catalogEndpoint(a *model.Account) (string, error) {
	ep := strings.TrimRight(strings.TrimSpace(a.Endpoint), "/")
	if ep == "" {
		return "", errors.New("Iceberg: 请填写 Catalog Endpoint")
	}
	if !strings.Contains(ep, "://") {
		ep = "https://" + ep
	}
	return ep, nil
}

// managementBase 从 Catalog Endpoint 推导 Lakekeeper 管理 API 根地址：
// 目录地址通常形如 https://host/catalog，管理 API 位于 https://host/management/v1/...。
func managementBase(catalog string) string {
	base := strings.TrimRight(catalog, "/")
	if strings.HasSuffix(strings.ToLower(base), "/catalog") {
		base = base[:len(base)-len("/catalog")]
	}
	return base
}

type apiError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    int    `json:"code"`
	} `json:"error"`
}

func apiErrorMessage(body []byte, status int) string {
	var ae apiError
	if err := json.Unmarshal(body, &ae); err == nil && ae.Error.Message != "" {
		return ae.Error.Message
	}
	return compactBody(body)
}

func doJSON(ctx context.Context, method, rawURL, token, projectID string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if projectID != "" {
		req.Header.Set("x-project-id", projectID)
	}
	resp, err := proxy.RawClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, apiErrorMessage(body, resp.StatusCode))
	}
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("响应解析失败: %w", err)
	}
	return nil
}

// TestConnection 验证 OAuth2 凭证并尝试列出可访问的 warehouse。
func TestConnection(a *model.Account) error {
	if _, err := GetToken(a); err != nil {
		return err
	}
	if _, err := ListWarehouses(a); err != nil {
		return fmt.Errorf("Iceberg 连接失败: %w", err)
	}
	return nil
}

// ListWarehouses 列出当前凭证可访问的所有项目下的全部 warehouse。
func ListWarehouses(a *model.Account) ([]Warehouse, error) {
	token, err := GetToken(a)
	if err != nil {
		return nil, err
	}
	catalog, err := catalogEndpoint(a)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base := managementBase(catalog)
	var projResp struct {
		Projects []struct {
			ProjectID   string `json:"project-id"`
			ProjectName string `json:"project-name"`
		} `json:"projects"`
	}
	if err := doJSON(ctx, http.MethodGet, base+"/management/v1/project-list", token, "", &projResp); err != nil {
		return nil, fmt.Errorf("列出项目失败: %w", err)
	}
	var out []Warehouse
	for _, p := range projResp.Projects {
		var whResp struct {
			Warehouses []struct {
				ID             string `json:"id"`
				Name           string `json:"name"`
				ProjectID      string `json:"project-id"`
				Status         string `json:"status"`
				StorageProfile struct {
					Type string `json:"type"`
				} `json:"storage-profile"`
			} `json:"warehouses"`
		}
		if err := doJSON(ctx, http.MethodGet, base+"/management/v1/warehouse", token, p.ProjectID, &whResp); err != nil {
			return nil, fmt.Errorf("列出项目 %s 的 warehouse 失败: %w", p.ProjectName, err)
		}
		for _, w := range whResp.Warehouses {
			pid := w.ProjectID
			if pid == "" {
				pid = p.ProjectID
			}
			out = append(out, Warehouse{
				ID:          w.ID,
				Name:        w.Name,
				ProjectID:   pid,
				ProjectName: p.ProjectName,
				Key:         pid + "/" + w.Name,
				StorageType: w.StorageProfile.Type,
				Status:      w.Status,
			})
		}
	}
	// 为每个 warehouse 生成唯一、可用作 DuckDB 标识符的别名。
	used := map[string]int{}
	for i := range out {
		baseAlias := sanitizeAlias(out[i].Name)
		used[baseAlias]++
		if used[baseAlias] > 1 {
			out[i].Alias = fmt.Sprintf("%s_%d", baseAlias, used[baseAlias])
		} else {
			out[i].Alias = baseAlias
		}
	}
	return out, nil
}

func sanitizeAlias(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if s == "" {
		s = "warehouse"
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "_" + s
	}
	return s
}

func warehousePrefix(ctx context.Context, catalog, token, warehouseKey string) (string, error) {
	u := catalog + "/v1/config?warehouse=" + url.QueryEscape(warehouseKey)
	var cfg struct {
		Defaults struct {
			Prefix string `json:"prefix"`
		} `json:"defaults"`
		Overrides struct {
			Prefix string `json:"prefix"`
		} `json:"overrides"`
	}
	if err := doJSON(ctx, http.MethodGet, u, token, "", &cfg); err != nil {
		return "", fmt.Errorf("获取 warehouse 配置失败: %w", err)
	}
	prefix := cfg.Defaults.Prefix
	if prefix == "" {
		prefix = cfg.Overrides.Prefix
	}
	if prefix == "" {
		return "", errors.New("无法从 catalog 配置中获取 prefix")
	}
	return prefix, nil
}

func encodeNamespace(parts []string) string {
	joined := strings.Join(parts, "\x1f")
	return url.PathEscape(joined)
}

// ListNamespaces 列出指定 warehouse 下的 namespace。
func ListNamespaces(a *model.Account, warehouseKey string) ([]Namespace, error) {
	token, err := GetToken(a)
	if err != nil {
		return nil, err
	}
	catalog, err := catalogEndpoint(a)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	prefix, err := warehousePrefix(ctx, catalog, token, warehouseKey)
	if err != nil {
		return nil, err
	}
	var out []Namespace
	pageToken := ""
	for i := 0; i < 1000; i++ {
		u := catalog + "/v1/" + url.PathEscape(prefix) + "/namespaces?pageSize=1000"
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			Namespaces [][]string `json:"namespaces"`
			NextToken  string     `json:"next-page-token"`
		}
		if err := doJSON(ctx, http.MethodGet, u, token, "", &resp); err != nil {
			return nil, fmt.Errorf("列出数据集命名空间失败: %w", err)
		}
		for _, parts := range resp.Namespaces {
			out = append(out, Namespace{Parts: parts, Name: strings.Join(parts, ".")})
		}
		if resp.NextToken == "" || resp.NextToken == pageToken {
			break
		}
		pageToken = resp.NextToken
	}
	return out, nil
}

// ListTables 列出指定 namespace 下的所有 table（数据集）。
func ListTables(a *model.Account, warehouseKey string, namespace []string) ([]Table, error) {
	token, err := GetToken(a)
	if err != nil {
		return nil, err
	}
	catalog, err := catalogEndpoint(a)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	prefix, err := warehousePrefix(ctx, catalog, token, warehouseKey)
	if err != nil {
		return nil, err
	}
	nsEnc := encodeNamespace(namespace)
	var out []Table
	pageToken := ""
	for i := 0; i < 1000; i++ {
		u := catalog + "/v1/" + url.PathEscape(prefix) + "/namespaces/" + nsEnc + "/tables?pageSize=1000"
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			Identifiers []struct {
				Namespace []string `json:"namespace"`
				Name      string   `json:"name"`
			} `json:"identifiers"`
			NextToken string `json:"next-page-token"`
		}
		if err := doJSON(ctx, http.MethodGet, u, token, "", &resp); err != nil {
			return nil, fmt.Errorf("列出数据集失败: %w", err)
		}
		for _, id := range resp.Identifiers {
			out = append(out, Table{
				Namespace:     id.Namespace,
				NamespaceName: strings.Join(id.Namespace, "."),
				Name:          id.Name,
			})
		}
		if resp.NextToken == "" || resp.NextToken == pageToken {
			break
		}
		pageToken = resp.NextToken
	}
	return out, nil
}

// GetTable 获取 table 元数据（当前 schema 的字段定义）。
func GetTable(a *model.Account, warehouseKey string, namespace []string, tableName string) (TableDetail, error) {
	token, err := GetToken(a)
	if err != nil {
		return TableDetail{}, err
	}
	catalog, err := catalogEndpoint(a)
	if err != nil {
		return TableDetail{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	prefix, err := warehousePrefix(ctx, catalog, token, warehouseKey)
	if err != nil {
		return TableDetail{}, err
	}
	u := catalog + "/v1/" + url.PathEscape(prefix) + "/namespaces/" + encodeNamespace(namespace) + "/tables/" + url.PathEscape(tableName)
	var resp struct {
		Metadata struct {
			CurrentSchemaID int    `json:"current-schema-id"`
			Location        string `json:"location"`
			Schemas         []struct {
				SchemaID int `json:"schema-id"`
				Fields   []struct {
					ID       int             `json:"id"`
					Name     string          `json:"name"`
					Required bool            `json:"required"`
					Type     json.RawMessage `json:"type"`
					Doc      string          `json:"doc"`
				} `json:"fields"`
			} `json:"schemas"`
		} `json:"metadata"`
	}
	if err := doJSON(ctx, http.MethodGet, u, token, "", &resp); err != nil {
		return TableDetail{}, fmt.Errorf("获取数据集元数据失败: %w", err)
	}
	detail := TableDetail{NamespaceName: strings.Join(namespace, "."), Name: tableName, Location: resp.Metadata.Location}
	var chosen []struct {
		ID       int             `json:"id"`
		Name     string          `json:"name"`
		Required bool            `json:"required"`
		Type     json.RawMessage `json:"type"`
		Doc      string          `json:"doc"`
	}
	for _, sc := range resp.Metadata.Schemas {
		if sc.SchemaID == resp.Metadata.CurrentSchemaID {
			chosen = sc.Fields
			break
		}
	}
	if chosen == nil && len(resp.Metadata.Schemas) > 0 {
		chosen = resp.Metadata.Schemas[0].Fields
	}
	for _, f := range chosen {
		detail.Columns = append(detail.Columns, Column{
			ID:       f.ID,
			Name:     f.Name,
			Required: f.Required,
			Type:     formatIcebergType(f.Type),
			Doc:      f.Doc,
		})
	}
	return detail, nil
}

func formatIcebergType(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			return str
		}
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		return compact.String()
	}
	return s
}
