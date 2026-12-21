package db

// 任务级测试凭据（测试账号库）：用户声明（source=user，密码可空表示「agent 注册后回填」）
// 与 agent 自主登记（source=agent，必须带密码）。密码静态加密存储（secrets.go），
// 库内密码为静态加密密文；HTTP 接口与 agent 工具在授权上下文内返回解密后的明文。

import (
	"context"
	"errors"
	"strings"
	"time"
)

// TaskCredential 是一条任务级测试账号。
type TaskCredential struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	Domain    string    `json:"domain"`
	Username  string    `json:"username"`
	Password  string    `json:"-"` // 解密后的明文；不参与 JSON 序列化，HTTP 侧由 DTO 单独输出
	Source    string    `json:"source"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TaskCredentialInput 是一次 upsert 的入参。
type TaskCredentialInput struct {
	Domain   string
	Username string
	Password string
	Source   string
	Note     string
}

// ErrTaskCredentialInvalid 表示 domain/username 缺失。
var ErrTaskCredentialInvalid = errors.New("credential domain and username are required")

// Normalize 校验并规范化入参：去首尾空格；source 非 agent 一律规整为 user；
// domain/username 必填；agent 来源必须带密码；空密码仅允许 source=user。
func (in TaskCredentialInput) Normalize() (TaskCredentialInput, error) {
	in.Domain = strings.TrimSpace(in.Domain)
	in.Username = strings.TrimSpace(in.Username)
	in.Password = strings.TrimSpace(in.Password)
	in.Note = strings.TrimSpace(in.Note)
	if in.Source != "agent" {
		in.Source = "user"
	}
	if in.Domain == "" || in.Username == "" {
		return in, ErrTaskCredentialInvalid
	}
	if in.Password == "" && in.Source == "agent" {
		return in, errors.New("agent-recorded credentials need the password that was set")
	}
	return in, nil
}

// UpsertTaskCredential 写入或更新 (task_id, domain, username) 这一条：
// 同一账号重复登记时原地覆盖密码，note 为空时保留旧值。
func (d *DB) UpsertTaskCredential(taskID int64, in TaskCredentialInput) (TaskCredential, error) {
	in, err := in.Normalize()
	if err != nil {
		return TaskCredential{}, err
	}
	pass, err := sealSecret(colCredPass, in.Password)
	if err != nil {
		return TaskCredential{}, err
	}
	var c TaskCredential
	err = d.QueryRow(`
		INSERT INTO task_credentials (task_id, domain, username, password, source, note)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (task_id, domain, username) DO UPDATE
		SET password = EXCLUDED.password,
		    source   = EXCLUDED.source,
		    note     = CASE WHEN EXCLUDED.note = '' THEN task_credentials.note ELSE EXCLUDED.note END,
		    updated_at = now()
		RETURNING id, task_id, domain, username, password, source, note, created_at, updated_at`,
		taskID, in.Domain, in.Username, pass, in.Source, in.Note).
		Scan(&c.ID, &c.TaskID, &c.Domain, &c.Username, &c.Password, &c.Source, &c.Note, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return TaskCredential{}, err
	}
	c.Password = in.Password
	return c, nil
}

// TaskCredentials 按任务列出全部凭据（按 id 升序：用户声明的排在前面）。
func (d *DB) TaskCredentials(taskID int64) ([]TaskCredential, error) {
	return d.TaskCredentialsContext(context.Background(), taskID)
}

// TaskCredentialsContext 同 TaskCredentials，带上下文。
func (d *DB) TaskCredentialsContext(ctx context.Context, taskID int64) ([]TaskCredential, error) {
	rows, err := d.QueryContext(ctx, `
		SELECT id, task_id, domain, username, password, source, note, created_at, updated_at
		FROM task_credentials WHERE task_id = $1 ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskCredential
	for rows.Next() {
		var c TaskCredential
		if err := rows.Scan(&c.ID, &c.TaskID, &c.Domain, &c.Username, &c.Password, &c.Source, &c.Note, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if c.Password, err = openSecret(colCredPass, c.Password); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteTaskCredential 删除一条凭据；taskID 限定作用域，旧请求不能跨任务删除。
func (d *DB) DeleteTaskCredential(taskID, id int64) error {
	tag, err := d.Exec(`DELETE FROM task_credentials WHERE id = $1 AND task_id = $2`, id, taskID)
	if err != nil {
		return err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return errors.New("credential not found")
	}
	return nil
}

// ExplorationStore 上的薄封装：ToolSet 已持有任务的 ExplorationStore，
// 注入概览凭据块时无需额外接线。
func (s *ExplorationStore) TaskCredentialsForTask(taskID int64) ([]TaskCredential, error) {
	if s == nil || s.db == nil || taskID <= 0 {
		return nil, nil
	}
	return s.db.TaskCredentials(taskID)
}
