package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
)

func countWorkspaces(t *testing.T, q db.Querier) int {
	t.Helper()
	var n int
	if err := q.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM workspaces WHERE id LIKE 'ws\_%' ESCAPE '\'`).
		Scan(&n); err != nil {
		t.Fatalf("count workspaces: %v", err)
	}
	return n
}

func insertWorkspace(t *testing.T, q db.Querier, id string) {
	t.Helper()
	if _, err := q.ExecContext(t.Context(), `INSERT INTO workspaces (id, name) VALUES (?, ?)`, id, id); err != nil {
		t.Fatalf("insert workspace %s: %v", id, err)
	}
}

func TestInTx_CommitsOnNil(t *testing.T) {
	d := openTestDB(t)
	err := d.InTx(t.Context(), func(tx *db.DB) error {
		insertWorkspace(t, tx.W(), "ws_commit")
		return nil
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if n := countWorkspaces(t, d.Reader); n != 1 {
		t.Fatalf("workspaces after commit = %d, want 1", n)
	}
}

func TestInTx_RollsBackOnError(t *testing.T) {
	d := openTestDB(t)
	boom := errors.New("boom")
	err := d.InTx(t.Context(), func(tx *db.DB) error {
		insertWorkspace(t, tx.W(), "ws_rollback")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("InTx error = %v, want boom", err)
	}
	if n := countWorkspaces(t, d.Reader); n != 0 {
		t.Fatalf("workspaces after rollback = %d, want 0", n)
	}
}

func TestInTx_RollsBackOnPanic(t *testing.T) {
	d := openTestDB(t)
	func() {
		defer func() { _ = recover() }()
		_ = d.InTx(t.Context(), func(tx *db.DB) error {
			insertWorkspace(t, tx.W(), "ws_panic")
			panic("boom")
		})
	}()
	if n := countWorkspaces(t, d.Reader); n != 0 {
		t.Fatalf("workspaces after panic = %d, want 0", n)
	}
	// The writer connection was released: another transaction can start.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := d.InTx(ctx, func(tx *db.DB) error { insertWorkspace(t, tx.W(), "ws_after"); return nil }); err != nil {
		t.Fatalf("InTx after panic: %v", err)
	}
}

func TestInTx_ReadsSeeUncommittedWrites(t *testing.T) {
	d := openTestDB(t)
	err := d.InTx(t.Context(), func(tx *db.DB) error {
		insertWorkspace(t, tx.W(), "ws_1")
		// Raw reads, sqlc reads and sqlc writes all run on the transaction.
		if n := countWorkspaces(t, tx.R()); n != 1 {
			t.Errorf("raw read in tx sees %d workspaces, want 1", n)
		}
		if _, err := tx.RQ.GetWorkspaceByID(t.Context(), "ws_1"); err != nil {
			t.Errorf("sqlc read in tx does not see its own write: %v", err)
		}
		if _, err := tx.WQ.CreateWorkspace(
			t.Context(),
			dbgen.CreateWorkspaceParams{ID: "ws_2", Name: "two"},
		); err != nil {
			t.Errorf("sqlc write in tx: %v", err)
		}
		if n := countWorkspaces(t, tx.R()); n != 2 {
			t.Errorf("raw read after sqlc write sees %d workspaces, want 2", n)
		}
		// Nothing is visible outside until commit.
		if n := countWorkspaces(t, d.Reader); n != 0 {
			t.Errorf("reader pool sees %d uncommitted workspaces, want 0", n)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if n := countWorkspaces(t, d.Reader); n != 2 {
		t.Fatalf("workspaces after commit = %d, want 2", n)
	}
}

func TestInTx_NestedJoinsOuterTransaction(t *testing.T) {
	d := openTestDB(t)
	boom := errors.New("boom")
	err := d.InTx(t.Context(), func(outer *db.DB) error {
		insertWorkspace(t, outer.W(), "ws_outer")
		// A nested InTx must not wait for a second writer connection.
		inner := outer.InTx(t.Context(), func(tx *db.DB) error {
			insertWorkspace(t, tx.W(), "ws_inner")
			return nil
		})
		if inner != nil {
			t.Errorf("nested InTx: %v", inner)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("InTx error = %v, want boom", err)
	}
	if n := countWorkspaces(t, d.Reader); n != 0 {
		t.Fatalf("outer rollback must discard the nested write too, got %d workspaces", n)
	}
}
