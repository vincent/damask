package app_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb/stores"
)

func seedUserAndWorkspace(ctx context.Context, tx reposqlc.Stores) error {
	if _, err := tx.User.Create(ctx, repository.User{
		ID: "usr_tx", Email: "tx@example.com", PasswordHash: "x", Name: "tx",
	}); err != nil {
		return err
	}
	_, err := tx.Workspace.Create(ctx, repository.Workspace{ID: "ws_tx", Name: "tx"})
	return err
}

func TestStores_WithTx_CommitsAcrossRepositories(t *testing.T) {
	ctx := context.Background()
	_, st := stores.New(t)

	err := st.WithTx(ctx, func(tx reposqlc.Stores) error {
		if err := seedUserAndWorkspace(ctx, tx); err != nil {
			return err
		}
		// Reads inside the transaction see its own uncommitted writes.
		_, err := tx.Workspace.GetByID(ctx, "ws_tx")
		return err
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if _, err = st.User.GetByID(ctx, "usr_tx"); err != nil {
		t.Errorf("user not committed: %v", err)
	}
	if _, err = st.Workspace.GetByID(ctx, "ws_tx"); err != nil {
		t.Errorf("workspace not committed: %v", err)
	}
}

func TestStores_WithTx_RollsBackAllRepositoriesOnError(t *testing.T) {
	ctx := context.Background()
	_, st := stores.New(t)
	boom := errors.New("boom")

	err := st.WithTx(ctx, func(tx reposqlc.Stores) error {
		if err := seedUserAndWorkspace(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Workspace.GetByID(ctx, "ws_tx"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WithTx error = %v, want %v", err, boom)
	}
	if _, err = st.User.GetByID(ctx, "usr_tx"); err == nil {
		t.Errorf("user survived rollback")
	}
	if _, err = st.Workspace.GetByID(ctx, "ws_tx"); err == nil {
		t.Errorf("workspace survived rollback")
	}

	// The single writer connection must have been released.
	if err = st.WithTx(ctx, func(tx reposqlc.Stores) error { return seedUserAndWorkspace(ctx, tx) }); err != nil {
		t.Fatalf("WithTx after rollback: %v", err)
	}
}
