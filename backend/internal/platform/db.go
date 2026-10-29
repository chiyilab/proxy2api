package platform

import (
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"

	"github.com/cyi-cc/proxy2api/backend/db"
	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// DB SQLite 数据面：单文件库，WAL + busy_timeout，fun 装配时跑迁移。
type DB struct {
	Cfg *config.Config `fun:"auto"`
	*sql.DB
	Q *store.Queries
}

func (d *DB) New() error {
	path := d.Cfg.SQLitePath + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	dbh, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("sqlite open: %w", err)
	}
	if err := dbh.Ping(); err != nil {
		return fmt.Errorf("sqlite ping: %w", err)
	}
	if err := runMigrations(dbh); err != nil {
		return fmt.Errorf("sqlite migrate: %w", err)
	}
	if err := seedAdmin(dbh); err != nil {
		return fmt.Errorf("sqlite seed admin: %w", err)
	}
	d.DB = dbh
	d.Q = store.New(dbh)
	return nil
}

// seedAdmin 首次启动种入默认管理员：admin / admin123（bcrypt）。
// 已存在任意 admin 角色用户时跳过——改过密码不会被重置。
func seedAdmin(dbh *sql.DB) error {
	var n int
	if err := dbh.QueryRow(`SELECT count(*) FROM users WHERE role = 'admin'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = dbh.Exec(
		`INSERT INTO users (username, email, password_hash, role) VALUES ('admin', 'admin@local', ?, 'admin')`,
		string(hash),
	)
	return err
}

// runMigrations 按文件名序执行迁移，_migrations 表记已应用版本，
// 已跑过的文件跳过；单文件多语句逐段拆分执行。
func runMigrations(dbh *sql.DB) error {
	if _, err := dbh.Exec(`CREATE TABLE IF NOT EXISTS _migrations (
		name       TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return err
	}
	names, err := fs.Glob(db.Migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := name[strings.LastIndex(name, "/")+1:]
		var done int
		if err := dbh.QueryRow(`SELECT count(*) FROM _migrations WHERE name = ?`, base).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		raw, err := db.Migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := dbh.Begin()
		if err != nil {
			return err
		}
		for _, stmt := range strings.Split(string(raw), ";") {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			if _, err := tx.Exec(stmt); err != nil {
				tx.Rollback() //nolint:errcheck
				return fmt.Errorf("%s: %w", base, err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO _migrations (name) VALUES (?)`, base); err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
