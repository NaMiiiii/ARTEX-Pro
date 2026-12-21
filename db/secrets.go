package db

// 静态加密（at-rest secrets）：把凭据类敏感列以 AES-256-GCM 加密后存入 PostgreSQL。
//
// 本文件是 ARTEX-main db/secrets.go 的裁剪版：仅覆盖本项目实际启用的列
// （当前为 task_credentials.password）。main 的完整 secretColumns 引用了 Pro 不存在的
// 表（chat_bridges / proxy_pool / traffic_rewrite_rules / traffic_tamper_hooks 等），
// 整套复制会在启动回填/校验时查表失败，因此这里只保留需要的列；后续要扩展覆盖范围时
// 按 Pro 实际存在的表逐列追加即可。
//
// 约定：
//   - 密文格式 enc:v1:<base64(nonce||ciphertext)>；AAD 固定为 "<table>.<column>"。
//   - 密钥来源：环境变量 ARTEX_SECRET_KEY（32 字节，base64 或 hex）优先；否则读取
//     数据目录下的 secret.key（固定路径 <dataDir>/secret.key，位于持久化卷内）。
//   - 密钥缺失/错误而库内已有密文时拒绝启动（fail-closed），绝不自动生成新密钥覆盖。
//   - 启动时对遗留明文行做一次幂等回填。

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	secretPrefix  = "enc:v1:"
	secretKeyEnv  = "ARTEX_SECRET_KEY"
	secretKeyFile = "secret.key"
)

// secretColumn 描述一个需要静态加密的列。
type secretColumn struct {
	table string
	col   string
}

// aad 返回该列的附加认证数据；一经上线不可更改，否则旧密文无法解开。
func (c secretColumn) aad() string {
	return c.table + "." + c.col
}

var (
	// colCredPass 是任务级测试凭据的密码列（落库密文，HTTP/agent 侧读明文）。
	colCredPass = secretColumn{"task_credentials", "password"}

	// secretColumns 是本项目启用的加密列清单（裁剪自 main，仅保留 Pro 实际存在的表）。
	secretColumns = []secretColumn{colCredPass}
)

var errNoSecretKey = errors.New("secrets at rest: key not initialized")

// secretBox 持有一个 AES-256-GCM 实例。
type secretBox struct {
	aead cipher.AEAD
}

var activeSecretBox atomic.Pointer[secretBox]

// SecretsReady 报告静态加密密钥是否已就绪（启动时 InitSecrets 成功后才为 true）。
func SecretsReady() bool { return activeSecretBox.Load() != nil }

func newSecretBox(key []byte) (*secretBox, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secret key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &secretBox{aead: aead}, nil
}

func isSealed(v string) bool { return strings.HasPrefix(v, secretPrefix) }

// encrypt 加密一个非空明文；空串保持为空（「空密码=待 agent 生成」语义不加密）。
func (b *secretBox) encrypt(aad, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return secretPrefix + base64.StdEncoding.EncodeToString(ct), nil
}

func (b *secretBox) decrypt(aad, v string) (string, error) {
	if !isSealed(v) {
		return "", fmt.Errorf("secrets at rest: value is not encrypted (%s)", aad)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, secretPrefix))
	if err != nil {
		return "", fmt.Errorf("secrets at rest: decode %s: %w", aad, err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("secrets at rest: short ciphertext (%s)", aad)
	}
	nonce, ct := raw[:ns], raw[ns:]
	pt, err := b.aead.Open(nil, nonce, ct, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("secrets at rest: decrypt %s: %w", aad, err)
	}
	return string(pt), nil
}

// sealSecret 加密一列的值：空串原样返回；已是密文则原样返回；未初始化密钥报错。
func sealSecret(c secretColumn, v string) (string, error) {
	if v == "" || isSealed(v) {
		return v, nil
	}
	box := activeSecretBox.Load()
	if box == nil {
		return "", errNoSecretKey
	}
	return box.encrypt(c.aad(), v)
}

// openSecret 解密一列的值：空串/历史明文原样返回；密文在密钥未初始化或解不开时报错
// （绝不把失败当成明文放行）。
func openSecret(c secretColumn, v string) (string, error) {
	if v == "" || !isSealed(v) {
		return v, nil
	}
	box := activeSecretBox.Load()
	if box == nil {
		return "", errNoSecretKey
	}
	return box.decrypt(c.aad(), v)
}

// parseSecretKey 接受 32 字节的 base64 或 hex 文本。
func parseSecretKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if k, err := base64.StdEncoding.DecodeString(s); err == nil && len(k) == 32 {
		return k, nil
	}
	if k, err := hex.DecodeString(s); err == nil && len(k) == 32 {
		return k, nil
	}
	return nil, errors.New("must be 32 bytes, base64 or hex encoded")
}

// InitSecrets 加载密钥（ARTEX_SECRET_KEY > keyDir/secret.key > 新生成），校验既有密文，
// 并加密历史明文行。在 schema 迁移锁内执行，避免并发实例重复回填。
func (d *DB) InitSecrets(keyDir string) error {
	ctx := context.Background()
	return withSchemaMigrationLock(ctx, d.DB, func(conn *sql.Conn) error {
		key, err := loadSecretKey(ctx, conn, keyDir)
		if err != nil {
			return err
		}
		box, err := newSecretBox(key)
		if err != nil {
			return err
		}
		// 用一把与密文不匹配的密钥会在这里失败，从而阻止带着坏密钥继续启动。
		if err := checkSecretKey(ctx, conn, box); err != nil {
			return err
		}
		n, err := backfillSecrets(ctx, conn, box)
		if err != nil {
			return err
		}
		activeSecretBox.Store(box)
		log.Printf("[secrets] 静态加密就绪（本次回填明文 %d 条）", n)
		return nil
	})
}

// checkSecretKey 逐条尝试打开每列的每个密文，密钥不匹配或数据损坏都会在启动时暴露。
func checkSecretKey(ctx context.Context, conn *sql.Conn, box *secretBox) error {
	for _, c := range secretColumns {
		if err := checkSecretColumn(ctx, conn, box, c); err != nil {
			return fmt.Errorf("secret key check: %w", err)
		}
	}
	return nil
}

func checkSecretColumn(ctx context.Context, conn *sql.Conn, box *secretBox, c secretColumn) error {
	rows, err := conn.QueryContext(ctx,
		`SELECT `+c.col+` FROM `+c.table+` WHERE `+c.col+` LIKE 'enc:v1:%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		if _, err := box.decrypt(c.aad(), v); err != nil {
			return err
		}
	}
	return rows.Err()
}

// loadSecretKey 解析密钥来源；没有任何来源时，仅在库内不存在密文的前提出新生成。
func loadSecretKey(ctx context.Context, conn *sql.Conn, keyDir string) ([]byte, error) {
	if v := strings.TrimSpace(os.Getenv(secretKeyEnv)); v != "" {
		k, err := parseSecretKey(v)
		if err != nil {
			return nil, fmt.Errorf("%s %w", secretKeyEnv, err)
		}
		return k, nil
	}
	path := filepath.Join(keyDir, secretKeyFile)
	if data, err := os.ReadFile(path); err == nil {
		// 手工拷贝/恢复出来的密钥文件可能权限过宽，使用前收紧到 0600。
		if fi, statErr := os.Stat(path); statErr != nil {
			return nil, fmt.Errorf("stat secret key: %w", statErr)
		} else if perm := fi.Mode().Perm(); perm&0o077 != 0 || perm&0o400 == 0 {
			if err := os.Chmod(path, 0o600); err != nil {
				return nil, fmt.Errorf("chmod secret key: %w", err)
			}
		}
		k, err := parseSecretKey(string(data))
		if err != nil {
			return nil, fmt.Errorf("secret key %s %w", path, err)
		}
		return k, nil
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read secret key: %w", err)
	}
	// 没有任何密钥来源：只要库里已有密文就拒绝生成新密钥（否则旧密文永久不可解）。
	parts := make([]string, 0, len(secretColumns))
	for _, c := range secretColumns {
		parts = append(parts, `(SELECT count(*) FROM `+c.table+` WHERE `+c.col+` LIKE 'enc:v1:%')`)
	}
	var n int64
	if err := conn.QueryRowContext(ctx, `SELECT `+strings.Join(parts, "+")).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("库内已有 %d 条密文凭据但找不到密钥：请设置 %s 或恢复 %s（拒绝在已有密文时生成新密钥）",
			n, secretKeyEnv, path)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		return nil, fmt.Errorf("create secret key dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // 绝不覆盖已有密钥
	if err != nil {
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	if _, err = f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err == nil {
		err = f.Close()
	}
	if err != nil {
		f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	log.Printf("[secrets] 已生成新的密钥文件: %s（请随数据目录一并备份）", path)
	return key, nil
}

// backfillSecrets 加密所有历史明文行；已加密的跳过（幂等），UPDATE 带上旧值比较，
// 并发写入不会被覆盖。
func backfillSecrets(ctx context.Context, conn *sql.Conn, box *secretBox) (int, error) {
	total := 0
	for _, c := range secretColumns {
		var ids []int64
		var olds, news []string
		rows, err := conn.QueryContext(ctx,
			`SELECT id, `+c.col+`::text FROM `+c.table+` WHERE `+c.col+` IS NOT NULL AND `+c.col+` <> ''`)
		if err != nil {
			return total, err
		}
		for rows.Next() {
			var id int64
			var old string
			if err = rows.Scan(&id, &old); err != nil {
				break
			}
			if isSealed(old) {
				continue
			}
			nv, serr := box.encrypt(c.aad(), old)
			if serr != nil {
				err = fmt.Errorf("backfill %s id=%d: %w", c.aad(), id, serr)
				break
			}
			if nv != "" {
				ids, olds, news = append(ids, id), append(olds, old), append(news, nv)
			}
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err != nil {
			return total, err
		}
		for i := range ids {
			res, err := conn.ExecContext(ctx,
				`UPDATE `+c.table+` SET `+c.col+`=$1 WHERE id=$2 AND `+c.col+`::text=$3`,
				news[i], ids[i], olds[i])
			if err != nil {
				return total, fmt.Errorf("backfill %s id=%d: %w", c.aad(), ids[i], err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				total++
			}
		}
	}
	return total, nil
}
