package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"cloudshelf/internal/model"
	"cloudshelf/internal/parquetview"
)

// ParquetDataDTO 是一页 parquet 预览数据。
type ParquetDataDTO struct {
	Headers   []string
	Rows      [][]string
	Total     int64
	FileTotal int64
}

// OpenLocalParquet 把一个本地 .parquet / .csv 文件注册为持久化的 local 账号（名称为 local/{文件名}）。
// 同一路径重复打开时返回已存在的账号（不再新增）。
func (a *App) OpenLocalParquet(path string) (AccountDTO, error) {
	s := a.currentStore()
	if s == nil {
		return AccountDTO{}, errors.New("账号库未解锁")
	}
	if strings.TrimSpace(path) == "" {
		return AccountDTO{}, errors.New("文件路径为空")
	}
	abs, err := filepath.Abs(filepath.FromSlash(path))
	if err != nil {
		return AccountDTO{}, err
	}
	ext := filepath.Ext(abs)
	if !strings.EqualFold(ext, ".parquet") && !strings.EqualFold(ext, ".csv") {
		return AccountDTO{}, errors.New("仅支持 .parquet 或 .csv 文件")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return AccountDTO{}, err
	}
	if info.IsDir() {
		return AccountDTO{}, errors.New("这是一个目录，请拖入 .parquet 或 .csv 文件")
	}

	if existing, ok, err := s.FindLocalAccountByPath(abs); err != nil {
		return AccountDTO{}, err
	} else if ok {
		return accountToDTO(existing), nil
	}

	acc := model.Account{
		Name:      "local/" + filepath.Base(abs),
		Provider:  "local",
		LocalPath: abs,
	}
	if err := s.AddAccount(&acc); err != nil {
		return AccountDTO{}, err
	}
	return accountToDTO(acc), nil
}

// RemoveLocalParquet 从账号库移除一个 local 账号（不会删除磁盘上的文件）。
func (a *App) RemoveLocalParquet(id int64) error {
	s := a.currentStore()
	if s == nil {
		return errors.New("账号库未解锁")
	}
	if _, ok, err := s.GetLocalPathByID(id); err != nil {
		return err
	} else if !ok {
		return errors.New("未找到该本地文件")
	}
	return s.DeleteAccount(id)
}

// ReadParquet 读取 local 账号对应 parquet 的一页数据。
// 路径始终取自账号库，忽略前端传入的值，避免任意文件读取。
func (a *App) ReadParquet(acc AccountDTO, offset, limit int) (ParquetDataDTO, error) {
	return a.QueryParquet(acc, offset, limit, nil)
}

// QueryParquet 按列筛选条件读取 local 账号对应 parquet 的一页数据。
func (a *App) QueryParquet(acc AccountDTO, offset, limit int, filters []parquetview.ColumnFilter) (ParquetDataDTO, error) {
	path, err := a.resolveLocalParquetPath(acc.ID)
	if err != nil {
		return ParquetDataDTO{}, err
	}
	t, err := parquetview.Query(path, int64(offset), int64(limit), filters)
	if err != nil {
		return ParquetDataDTO{}, err
	}
	return ParquetDataDTO{Headers: t.Headers, Rows: t.Rows, Total: t.Total, FileTotal: t.FileTotal}, nil
}

// ParquetDistinctValues 返回某列在当前其余列筛选条件下的不重复值，供表头筛选下拉框使用。
func (a *App) ParquetDistinctValues(acc AccountDTO, column string, filters []parquetview.ColumnFilter, search string) (parquetview.DistinctResult, error) {
	path, err := a.resolveLocalParquetPath(acc.ID)
	if err != nil {
		return parquetview.DistinctResult{}, err
	}
	res, err := parquetview.DistinctValues(path, column, filters, search, 0)
	if err != nil {
		return parquetview.DistinctResult{}, err
	}
	return *res, nil
}

func (a *App) resolveLocalParquetPath(id int64) (string, error) {
	s := a.currentStore()
	if s == nil {
		return "", errors.New("账号库未解锁")
	}
	path, ok, err := s.GetLocalPathByID(id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("该账号不是本地 parquet")
	}
	return path, nil
}
