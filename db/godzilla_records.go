package db

// 安全管理 → 内网作战：哥斯拉连接记录持久化。
// 成功建会话自动 upsert；列表不回显凭据，凭据仅供服务端一键重连取用。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// ErrGodzillaRecordConflict 编辑后的唯一键（task_id,url,pass,payload,cryption）与其它记录重复。
var ErrGodzillaRecordConflict = errors.New("已存在相同配置的连接记录")

// GodzillaRecord 是一条已保存的 webshell 连接记录（对应哥斯拉 GUI 的 shell 管理列表）。
type GodzillaRecord struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	AssetID   int64     `json:"asset_id"`
	URL       string    `json:"url"`
	Payload   string    `json:"payload"`
	Cryption  string    `json:"cryption"`
	Encoding  string    `json:"encoding"`
	ProxyType string    `json:"proxy_type"`
	ProxyHost string    `json:"proxy_host"`
	ProxyPort int       `json:"proxy_port"`
	Suffix    string    `json:"suffix"`
	Remark    string    `json:"remark"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// 凭据与连接参数仅在重连取用（GetGodzillaRecordForConnect），不进入任何列表响应。
	pass        string
	secretKey   string
	headers     string
	reqLeft     string
	reqRight    string
	connTimeout int
	readTimeout int
	c2Name      string
	c2Yaml      string
}

// GodzillaRecordInput 是 upsert 时的完整连接参数。
type GodzillaRecordInput struct {
	TaskID        int64
	AssetID       int64
	URL           string
	Pass          string
	SecretKey     string
	Payload       string
	Cryption      string
	Encoding      string
	Headers       string
	ReqLeft       string
	ReqRight      string
	ConnTimeout   int
	ReadTimeout   int
	ProxyType     string
	ProxyHost     string
	ProxyPort     int
	Suffix        string
	C2ProfileName string
	C2ProfileYaml string
}

const godzillaRecordCols = `id, task_id, asset_id, url, pass, secret_key, payload, cryption,
encoding, headers, req_left, req_right, conn_timeout, read_timeout,
proxy_type, proxy_host, proxy_port, suffix, c2_profile_name, c2_profile_yaml,
remark, created_at, updated_at`

func scanGodzillaRecord(row interface{ Scan(...any) error }) (*GodzillaRecord, error) {
	var r GodzillaRecord
	err := row.Scan(&r.ID, &r.TaskID, &r.AssetID, &r.URL, &r.pass, &r.secretKey,
		&r.Payload, &r.Cryption, &r.Encoding, &r.headers, &r.reqLeft, &r.reqRight,
		&r.connTimeout, &r.readTimeout, &r.ProxyType, &r.ProxyHost, &r.ProxyPort,
		&r.Suffix, &r.c2Name, &r.c2Yaml, &r.Remark, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// UpsertGodzillaRecord 保存或刷新一条连接记录。同一任务内 url+pass+payload+cryption
// 相同视为同一记录：更新连接参数并推进 updated_at，remark 保留用户已编辑的值。
func (d *DB) UpsertGodzillaRecord(ctx context.Context, in GodzillaRecordInput) (int64, error) {
	if in.TaskID <= 0 || strings.TrimSpace(in.URL) == "" || in.Pass == "" ||
		in.SecretKey == "" || in.Payload == "" || in.Cryption == "" {
		return 0, errors.New("连接记录字段不完整")
	}
	if strings.TrimSpace(in.Encoding) == "" {
		in.Encoding = "UTF-8"
	}
	if strings.TrimSpace(in.ProxyType) == "" {
		in.ProxyType = "NO_PROXY"
	}
	var id int64
	err := d.QueryRowContext(ctx, `
INSERT INTO godzilla_records (task_id, asset_id, url, pass, secret_key, payload, cryption,
    encoding, headers, req_left, req_right, conn_timeout, read_timeout,
    proxy_type, proxy_host, proxy_port, suffix, c2_profile_name, c2_profile_yaml)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
ON CONFLICT (task_id, url, pass, payload, cryption) DO UPDATE SET
    asset_id=EXCLUDED.asset_id, encoding=EXCLUDED.encoding, headers=EXCLUDED.headers,
    req_left=EXCLUDED.req_left, req_right=EXCLUDED.req_right,
    conn_timeout=EXCLUDED.conn_timeout, read_timeout=EXCLUDED.read_timeout,
    proxy_type=EXCLUDED.proxy_type, proxy_host=EXCLUDED.proxy_host, proxy_port=EXCLUDED.proxy_port,
    suffix=EXCLUDED.suffix, c2_profile_name=EXCLUDED.c2_profile_name,
    c2_profile_yaml=EXCLUDED.c2_profile_yaml, updated_at=now()
RETURNING id`,
		in.TaskID, in.AssetID, in.URL, in.Pass, in.SecretKey, in.Payload, in.Cryption,
		in.Encoding, in.Headers, in.ReqLeft, in.ReqRight, in.ConnTimeout, in.ReadTimeout,
		in.ProxyType, in.ProxyHost, in.ProxyPort, in.Suffix, in.C2ProfileName, in.C2ProfileYaml,
	).Scan(&id)
	return id, err
}

// ListGodzillaRecords 返回任务的连接记录（按更新时间倒序）。不回显凭据。
func (d *DB) ListGodzillaRecords(ctx context.Context, taskID int64, limit int) ([]*GodzillaRecord, error) {
	if taskID <= 0 {
		return nil, errors.New("taskID 必填")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := d.QueryContext(ctx, `SELECT `+godzillaRecordCols+`
FROM godzilla_records WHERE task_id=$1 ORDER BY updated_at DESC, id DESC LIMIT $2`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*GodzillaRecord{}
	for rows.Next() {
		r, err := scanGodzillaRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListAllGodzillaRecords 返回所有仍存在任务的连接记录（按更新时间倒序，默认 200 条，上限 500）。
// 已删除任务遗留的孤儿记录不返回（与 gzTaskExists 语义一致，避免展示无法操作的行）；不回显凭据。
func (d *DB) ListAllGodzillaRecords(ctx context.Context, limit int) ([]*GodzillaRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := d.QueryContext(ctx, `SELECT `+godzillaRecordCols+`
FROM godzilla_records
WHERE EXISTS (SELECT 1 FROM tasks t WHERE t.id = godzilla_records.task_id AND t.deleted_at IS NULL)
ORDER BY updated_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*GodzillaRecord{}
	for rows.Next() {
		r, err := scanGodzillaRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateGodzillaRecordRemark 更新备注。命中 0 行返回 sql.ErrNoRows。
func (d *DB) UpdateGodzillaRecordRemark(ctx context.Context, taskID, id int64, remark string) error {
	res, err := d.ExecContext(ctx, `UPDATE godzilla_records SET remark=$3, updated_at=now()
WHERE id=$2 AND task_id=$1`, taskID, id, strings.TrimSpace(remark))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// UpdateGodzillaRecord 按记录 ID 覆盖连接配置与备注（会话编辑，对应哥斯拉 shell 编辑）。
// 命中 0 行返回 sql.ErrNoRows；编辑后与其它记录唯一键重复返回 ErrGodzillaRecordConflict。
func (d *DB) UpdateGodzillaRecord(ctx context.Context, taskID, id int64, in GodzillaRecordInput, remark string) error {
	if taskID <= 0 || id <= 0 || strings.TrimSpace(in.URL) == "" || in.Pass == "" ||
		in.SecretKey == "" || in.Payload == "" || in.Cryption == "" {
		return errors.New("连接记录字段不完整")
	}
	if strings.TrimSpace(in.Encoding) == "" {
		in.Encoding = "UTF-8"
	}
	if strings.TrimSpace(in.ProxyType) == "" {
		in.ProxyType = "NO_PROXY"
	}
	res, err := d.ExecContext(ctx, `UPDATE godzilla_records SET
    asset_id=$3, url=$4, pass=$5, secret_key=$6, payload=$7, cryption=$8, encoding=$9,
    headers=$10, req_left=$11, req_right=$12, conn_timeout=$13, read_timeout=$14,
    proxy_type=$15, proxy_host=$16, proxy_port=$17, suffix=$18, c2_profile_name=$19,
    c2_profile_yaml=$20, remark=$21, updated_at=now()
WHERE id=$2 AND task_id=$1`,
		taskID, id, in.AssetID, in.URL, in.Pass, in.SecretKey, in.Payload, in.Cryption,
		in.Encoding, in.Headers, in.ReqLeft, in.ReqRight, in.ConnTimeout, in.ReadTimeout,
		in.ProxyType, in.ProxyHost, in.ProxyPort, in.Suffix, in.C2ProfileName, in.C2ProfileYaml,
		strings.TrimSpace(remark))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrGodzillaRecordConflict
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteGodzillaRecord 删除记录。命中 0 行返回 sql.ErrNoRows。
func (d *DB) DeleteGodzillaRecord(ctx context.Context, taskID, id int64) error {
	res, err := d.ExecContext(ctx, `DELETE FROM godzilla_records WHERE id=$2 AND task_id=$1`, taskID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetGodzillaRecordForConnect 取记录完整凭据与连接参数供服务端重连；
// 只允许服务端调用，凭据不外发。命中 0 行返回 sql.ErrNoRows。
func (d *DB) GetGodzillaRecordForConnect(ctx context.Context, taskID, id int64) (*GodzillaRecord, error) {
	row := d.QueryRowContext(ctx, `SELECT `+godzillaRecordCols+`
FROM godzilla_records WHERE id=$2 AND task_id=$1`, taskID, id)
	return scanGodzillaRecord(row)
}

// GodzillaRecordConnection 是重连所需的完整参数视图。
type GodzillaRecordConnection struct {
	AssetID       int64
	URL           string
	Pass          string
	SecretKey     string
	Payload       string
	Cryption      string
	Encoding      string
	Headers       string
	ReqLeft       string
	ReqRight      string
	ConnTimeout   int
	ReadTimeout   int
	ProxyType     string
	ProxyHost     string
	ProxyPort     int
	Suffix        string
	C2ProfileName string
	C2ProfileYaml string
}

// Connection 把记录转换为重连参数（含凭据）。
func (r *GodzillaRecord) Connection() GodzillaRecordConnection {
	return GodzillaRecordConnection{
		AssetID: r.AssetID, URL: r.URL, Pass: r.pass, SecretKey: r.secretKey,
		Payload: r.Payload, Cryption: r.Cryption, Encoding: r.Encoding,
		Headers: r.headers, ReqLeft: r.reqLeft, ReqRight: r.reqRight,
		ConnTimeout: r.connTimeout, ReadTimeout: r.readTimeout,
		ProxyType: r.ProxyType, ProxyHost: r.ProxyHost, ProxyPort: r.ProxyPort,
		Suffix: r.Suffix, C2ProfileName: r.c2Name, C2ProfileYaml: r.c2Yaml,
	}
}
