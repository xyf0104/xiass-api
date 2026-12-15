package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestWorkbenchAccountGroups(t *testing.T) {
	ctx := context.Background()
	groups := newGroupRepoCostRatioSQLite(t)
	client := groups.client
	groups.sql = client
	_, err := client.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS scheduler_outbox (
		event_type TEXT, account_id INTEGER, group_id INTEGER, payload BLOB, dedup_key TEXT UNIQUE
	)`)
	require.NoError(t, err)
	accounts := newAccountRepositoryWithSQL(client, client, nil)
	admin := service.NewAdminService(nil, groups, accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		client, nil, nil, nil, nil, nil, nil, nil, nil)
	createGroup := func(name string) int64 {
		group := &service.Group{Name: name, Platform: service.PlatformOpenAI, Status: service.StatusActive,
			SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1}
		require.NoError(t, groups.Create(ctx, group))
		return group.ID
	}
	first, second := createGroup("first"), createGroup("second")
	defaultID := createGroup("openai-default")
	create := func(name string, ids ...int64) (*service.Account, error) {
		return admin.CreateAccount(ctx, &service.CreateAccountInput{
			Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Concurrency: 1, GroupIDs: ids, SkipDefaultGroupBind: true,
			AllowOpenAIReauthorizationCredentials: true, PreserveOAuthWorkflowProxy: true,
		})
	}

	t.Run("selected groups survive readback in selection order", func(t *testing.T) {
		account, err := create("selected", second, first)
		require.NoError(t, err)
		read, err := accounts.GetByID(ctx, account.ID)
		require.NoError(t, err)
		require.Equal(t, []int64{second, first}, read.GroupIDs)
		require.Equal(t, account.GroupIDs, read.GroupIDs)
		require.Len(t, read.Groups, 2)
		require.Equal(t, "second", read.Groups[0].Name)
		require.Equal(t, 1, read.AccountGroups[0].Priority)
		require.Equal(t, 2, read.AccountGroups[1].Priority)
	})
	t.Run("repeated IDs bind only once", func(t *testing.T) {
		account, err := create("repeated", second, first, second)
		require.NoError(t, err)
		read, err := accounts.GetByID(ctx, account.ID)
		require.NoError(t, err)
		require.Equal(t, []int64{second, first}, read.GroupIDs)
		require.Equal(t, read.GroupIDs, account.GroupIDs)
	})
	t.Run("failed binding cannot leave an ungrouped account", func(t *testing.T) {
		before, err := client.Account.Query().Count(ctx)
		require.NoError(t, err)
		_, err = create("invalid-group", first, second+1000)
		require.Error(t, err)
		after, err := client.Account.Query().Count(ctx)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})
	t.Run("empty selection stays empty", func(t *testing.T) {
		account, err := create("empty")
		require.NoError(t, err)
		read, err := accounts.GetByID(ctx, account.ID)
		require.NoError(t, err)
		require.Empty(t, read.GroupIDs)
	})
	t.Run("resolved default survives deduplication when enabled", func(t *testing.T) {
		account, err := admin.CreateAccount(ctx, &service.CreateAccountInput{
			Name: "use-default", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Concurrency: 1, AllowOpenAIReauthorizationCredentials: true, PreserveOAuthWorkflowProxy: true,
		})
		require.NoError(t, err)
		read, err := accounts.GetByID(ctx, account.ID)
		require.NoError(t, err)
		require.Equal(t, []int64{defaultID}, read.GroupIDs)
		require.Equal(t, read.GroupIDs, account.GroupIDs)
	})
}

func TestWorkbenchAccountGroupsPostgresTransaction(t *testing.T) {
	bindErr := errors.New("synthetic membership insert failure")
	for _, tc := range []struct {
		name     string
		selected []int64
		wantErr  error
	}{
		{"commit together", []int64{14}, nil},
		{"rollback on group failure", []int64{14}, bindErr},
		{"duplicate remains a conflict", []int64{14}, service.ErrOpenAIOAuthEmailExists},
		{"no groups keeps standalone commit", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			// Any query sent outside the transaction would need a second connection.
			db.SetMaxOpenConns(1)
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			t.Cleanup(func() { _ = client.Close() })
			accounts := newAccountRepositoryWithSQL(client, db, nil)
			admin := service.NewAdminService(nil, nil, accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil,
				client, nil, nil, nil, nil, nil, nil, nil, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			duplicate := tc.wantErr == service.ErrOpenAIOAuthEmailExists
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT pg_advisory_xact_lock").WillReturnRows(sqlmock.NewRows([]string{"lock"}))
			mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(duplicate))
			if !duplicate {
				mock.ExpectQuery(`INSERT INTO "accounts"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(81))
				if len(tc.selected) == 0 {
					mock.ExpectCommit()
				}
				mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnResult(sqlmock.NewResult(1, 1))
				if len(tc.selected) > 0 {
					mock.ExpectQuery(`FROM "account_groups"`).WillReturnRows(sqlmock.NewRows([]string{"account_id", "group_id"}))
					insert := mock.ExpectExec(`INSERT INTO "account_groups"`)
					if tc.wantErr == bindErr {
						insert.WillReturnError(bindErr)
					} else {
						insert.WillReturnResult(sqlmock.NewResult(0, 1))
						mock.ExpectExec(`UPDATE "accounts"`).WillReturnResult(sqlmock.NewResult(0, 1))
						mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnResult(sqlmock.NewResult(2, 1))
						mock.ExpectCommit()
					}
				}
			}
			if tc.wantErr != nil {
				mock.ExpectRollback()
			}
			account, err := admin.CreateAccount(ctx, &service.CreateAccountInput{
				Name: "synthetic", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
				Credentials: map[string]any{"email": "synthetic@example.test"}, Concurrency: 1,
				GroupIDs: tc.selected, SkipDefaultGroupBind: true,
				AllowOpenAIReauthorizationCredentials: true, PreserveOAuthWorkflowProxy: true,
			})
			require.ErrorIs(t, err, tc.wantErr)
			require.NoError(t, mock.ExpectationsWereMet())
			if tc.wantErr == nil {
				require.Equal(t, tc.selected, account.GroupIDs)
			} else {
				require.Nil(t, account)
			}
		})
	}
}
