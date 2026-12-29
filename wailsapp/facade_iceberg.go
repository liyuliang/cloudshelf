package main

import (
	"cloudshelf/internal/iceberg"
)

// ---- Iceberg / Lakekeeper DTO ----

type IcebergWarehouseDTO struct {
	ID          string
	Name        string
	ProjectID   string
	ProjectName string
	Key         string
	Alias       string
	StorageType string
	Status      string
}

type IcebergNamespaceDTO struct {
	Parts []string
	Name  string
}

type IcebergTableDTO struct {
	Namespace     []string
	NamespaceName string
	Name          string
}

type IcebergColumnDTO struct {
	ID       int
	Name     string
	Type     string
	Required bool
	Doc      string
}

type IcebergTableDetailDTO struct {
	NamespaceName string
	Name          string
	Location      string
	Columns       []IcebergColumnDTO
}

type IcebergQueryResultDTO struct {
	Columns   []string
	Rows      [][]string
	RowCount  int
	Truncated bool
	ElapsedMs int64
}

func icebergQueryResultDTO(r iceberg.QueryResult) IcebergQueryResultDTO {
	out := IcebergQueryResultDTO{
		Columns:   r.Columns,
		Rows:      r.Rows,
		RowCount:  r.RowCount,
		Truncated: r.Truncated,
		ElapsedMs: r.ElapsedMs,
	}
	if out.Columns == nil {
		out.Columns = []string{}
	}
	if out.Rows == nil {
		out.Rows = [][]string{}
	}
	return out
}

// IcebergListWarehouses 列出当前凭证可访问的全部 warehouse。
func (a *App) IcebergListWarehouses(acc AccountDTO) ([]IcebergWarehouseDTO, error) {
	list, err := iceberg.ListWarehouses(toAccount(acc))
	if err != nil {
		return nil, err
	}
	out := make([]IcebergWarehouseDTO, 0, len(list))
	for _, w := range list {
		out = append(out, IcebergWarehouseDTO{
			ID:          w.ID,
			Name:        w.Name,
			ProjectID:   w.ProjectID,
			ProjectName: w.ProjectName,
			Key:         w.Key,
			Alias:       w.Alias,
			StorageType: w.StorageType,
			Status:      w.Status,
		})
	}
	return out, nil
}

// IcebergListNamespaces 列出指定 warehouse 下的 namespace。
func (a *App) IcebergListNamespaces(acc AccountDTO, warehouseKey string) ([]IcebergNamespaceDTO, error) {
	list, err := iceberg.ListNamespaces(toAccount(acc), warehouseKey)
	if err != nil {
		return nil, err
	}
	out := make([]IcebergNamespaceDTO, 0, len(list))
	for _, n := range list {
		out = append(out, IcebergNamespaceDTO{Parts: n.Parts, Name: n.Name})
	}
	return out, nil
}

// IcebergListTables 列出指定 namespace 下的数据集（table）。
func (a *App) IcebergListTables(acc AccountDTO, warehouseKey string, namespace []string) ([]IcebergTableDTO, error) {
	list, err := iceberg.ListTables(toAccount(acc), warehouseKey, namespace)
	if err != nil {
		return nil, err
	}
	out := make([]IcebergTableDTO, 0, len(list))
	for _, t := range list {
		out = append(out, IcebergTableDTO{
			Namespace:     t.Namespace,
			NamespaceName: t.NamespaceName,
			Name:          t.Name,
		})
	}
	return out, nil
}

// IcebergGetTable 获取数据集字段元数据。
func (a *App) IcebergGetTable(acc AccountDTO, warehouseKey string, namespace []string, table string) (IcebergTableDetailDTO, error) {
	d, err := iceberg.GetTable(toAccount(acc), warehouseKey, namespace, table)
	if err != nil {
		return IcebergTableDetailDTO{}, err
	}
	out := IcebergTableDetailDTO{
		NamespaceName: d.NamespaceName,
		Name:          d.Name,
		Location:      d.Location,
	}
	for _, c := range d.Columns {
		out.Columns = append(out.Columns, IcebergColumnDTO{
			ID:       c.ID,
			Name:     c.Name,
			Type:     c.Type,
			Required: c.Required,
			Doc:      c.Doc,
		})
	}
	return out, nil
}

// IcebergPreviewTable 用 DuckDB 预览数据集前 limit 行。
func (a *App) IcebergPreviewTable(acc AccountDTO, warehouseKey string, namespace []string, table string, limit int) (IcebergQueryResultDTO, error) {
	r, err := iceberg.PreviewTable(toAccount(acc), warehouseKey, namespace, table, limit)
	if err != nil {
		return IcebergQueryResultDTO{}, err
	}
	return icebergQueryResultDTO(r), nil
}

// IcebergRunSQL 执行用户输入的 SQL（附加所选 warehouse）。
func (a *App) IcebergRunSQL(acc AccountDTO, warehouseKey, sql string, limit int) (IcebergQueryResultDTO, error) {
	r, err := iceberg.RunSQL(toAccount(acc), warehouseKey, sql, limit)
	if err != nil {
		return IcebergQueryResultDTO{}, err
	}
	return icebergQueryResultDTO(r), nil
}
