package model

import "time"

type Account struct {
	ID              int64
	Name            string
	Provider        string // "s3"（默认）或 "sharepoint"
	Endpoint        string
	Region          string
	AccessKeyID     string
	SecretAccessKey string // 加密后的密文（base64）
	Bucket          string // S3: 指定桶名（留空则列出全部）
	UsePathStyle    bool
	TenantID        string    // SharePoint: Azure AD 租户 ID
	ClientID        string    // SharePoint: 应用注册客户端 ID
	ClientSecret    string    // SharePoint: 客户端密钥（加密存储）
	SiteURL         string    // SharePoint: 站点 URL
	OAuth2ServerURI string    // Iceberg: OAuth2 token 端点
	OAuth2Scope     string    // Iceberg: OAuth2 scope（默认 lakekeeper）
	LocalPath       string    // 本地 parquet 预览：文件绝对路径（仅内存使用，不入库）
	ReadOnly        bool      // 只读（由分享配置加载，仅内存使用，不入库）：禁止任何写操作
	ShareExpiresAt  time.Time // 分享有效期（仅内存使用，零值表示不限期）
	ShareSPPath     string    // 分享的 SharePoint 根目录路径（仅内存使用）：只读分享不允许回到该目录之上
}

func (a *Account) IsSharePoint() bool {
	return a.Provider == "sharepoint"
}

func (a *Account) IsRWS() bool {
	return a.Provider == "rws"
}

func (a *Account) IsLocal() bool {
	return a.Provider == "local"
}

func (a *Account) IsIceberg() bool {
	return a.Provider == "iceberg"
}

// ShareExpired 报告只读分享是否已过有效期。
func (a *Account) ShareExpired() bool {
	return !a.ShareExpiresAt.IsZero() && !time.Now().Before(a.ShareExpiresAt)
}
