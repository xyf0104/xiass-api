//go:build unit

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

type scopedTestSQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type scopedTestDB struct{ db *sql.DB }

func (s *scopedTestDB) sql(ctx context.Context) scopedTestSQL {
	if tx := dbent.TxFromContext(ctx); tx != nil {
		return tx.Client()
	}
	return s.db
}

func scopedAdminAccountTestDB(t *testing.T) (*scopedTestDB, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("SCOPED_ADMIN_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a dedicated SCOPED_ADMIN_TEST_DSN")
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		var err error
		dsn, err = pq.ParseURL(dsn)
		require.NoError(t, err)
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = base.Close() })
	schema := fmt.Sprintf("scoped_accounts_%d", time.Now().UnixNano())
	_, err = base.Exec(`CREATE SCHEMA ` + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`CREATE TABLE accounts(
		id BIGSERIAL PRIMARY KEY, name TEXT DEFAULT '', platform TEXT DEFAULT 'openai',
		type TEXT DEFAULT 'oauth', credentials JSONB DEFAULT '{}', status TEXT DEFAULT 'active',
		schedulable BOOLEAN DEFAULT true, error_message TEXT, temp_unschedulable_until TIMESTAMPTZ,
		temp_unschedulable_reason TEXT, deleted_at TIMESTAMPTZ, parent_account_id BIGINT,
		proxy_id BIGINT, expires_at TIMESTAMPTZ, updated_at TIMESTAMPTZ DEFAULT NOW());
		CREATE TABLE proxies(
		id BIGSERIAL PRIMARY KEY, protocol TEXT, host TEXT, port INT, username TEXT, password TEXT,
		status TEXT DEFAULT 'active', expires_at TIMESTAMPTZ, deleted_at TIMESTAMPTZ);`)
	require.NoError(t, err)
	return &scopedTestDB{db: db}, db
}

// Keep repository writes in the same Ent transaction used by scoped authorization.
type scopedAdminWriteTestRepo struct {
	AccountRepository
	login    *scopedTestDB
	failBind bool
}

func (r *scopedAdminWriteTestRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	a := &Account{ID: id}
	var credentials []byte
	rows, err := r.login.sql(ctx).QueryContext(ctx, `SELECT name,platform,type,status,credentials FROM accounts WHERE id=$1`, id)
	if err != nil {
		return nil, err
	}
	if !rows.Next() {
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrAccountNotFound
	}
	err = rows.Scan(&a.Name, &a.Platform, &a.Type, &a.Status, &credentials)
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(credentials, &a.Credentials); err != nil {
		return nil, err
	}
	rows, err = r.login.sql(ctx).QueryContext(ctx, `SELECT group_id FROM account_groups WHERE account_id=$1 ORDER BY group_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var group int64
		if err = rows.Scan(&group); err != nil {
			return nil, err
		}
		a.GroupIDs = append(a.GroupIDs, group)
	}
	return a, rows.Err()
}

func (r *scopedAdminWriteTestRepo) ListShadowsByParent(context.Context, int64) ([]*Account, error) {
	return nil, nil
}

func (r *scopedAdminWriteTestRepo) Update(ctx context.Context, a *Account) error {
	credentials, err := json.Marshal(a.Credentials)
	if err != nil {
		return err
	}
	_, err = r.login.sql(ctx).ExecContext(ctx, `UPDATE accounts SET name=$2,credentials=$3 WHERE id=$1`, a.ID, a.Name, string(credentials))
	return err
}

func (r *scopedAdminWriteTestRepo) Create(ctx context.Context, a *Account) error {
	rows, err := r.login.sql(ctx).QueryContext(ctx, `INSERT INTO accounts(name,platform,type) VALUES($1,$2,$3) RETURNING id`, a.Name, a.Platform, a.Type)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("account insert returned no ID")
	}
	return rows.Scan(&a.ID)
}

func (r *scopedAdminWriteTestRepo) BindGroups(ctx context.Context, id int64, groups []int64) error {
	if r.failBind {
		return errors.New("simulated group binding failure")
	}
	if _, err := r.login.sql(ctx).ExecContext(ctx, `DELETE FROM account_groups WHERE account_id=$1`, id); err != nil {
		return err
	}
	for _, group := range groups {
		if _, err := r.login.sql(ctx).ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, id, group); err != nil {
			return err
		}
	}
	return nil
}

type scopedAdminWriteTestGroups struct{ GroupRepository }

func (*scopedAdminWriteTestGroups) GetByID(_ context.Context, id int64) (*Group, error) {
	return &Group{ID: id}, nil
}
