//go:build integration

package jobs_test

import (
	"context"
	"testing"

	"damask/server/internal/queue"
	th "damask/server/internal/testhelpers"
)

// TestPurgeAuditLog_WorkspaceLevelEvents verifies the nightly purge removes
// workspace-level events past event_log_retention_days and keeps recent ones.
func TestPurgeAuditLog_WorkspaceLevelEvents(t *testing.T) {
	env := th.SetupTestApp(t)
	owner := th.Register(t, env, "Owner", "retention-owner@example.com", "password123")
	db := env.Database

	if _, err := db.Exec(`UPDATE workspaces SET event_log_retention_days = 30 WHERE id = ?`, owner.WorkspaceID); err != nil {
		t.Fatalf("set retention: %v", err)
	}
	insert := `INSERT INTO workspace_events (id, workspace_id, entity_type, entity_id, event_type, payload, created_at)
		VALUES (?, ?, 'recipe', 'rcp-1', 'recipe_created', '{}', datetime('now', ?))`
	if _, err := db.Exec(insert, "old", owner.WorkspaceID, "-40 days"); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	if _, err := db.Exec(insert, "recent", owner.WorkspaceID, "-1 days"); err != nil {
		t.Fatalf("insert recent: %v", err)
	}

	ctx := context.Background()
	if _, err := env.JobServer.EnqueueForTest(ctx, "system", queue.JobTypePurgeAuditLog, "{}"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	env.JobServer.DrainForTest(ctx)

	rows, err := db.Query(`SELECT id FROM workspace_events WHERE workspace_id = ?`, owner.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "recent" {
		t.Fatalf("remaining events = %v, want [recent]", ids)
	}
}
