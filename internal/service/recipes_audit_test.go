package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"damask/server/internal/audit"
	"damask/server/internal/repository/memory"
	"damask/server/internal/service"
)

func TestRecipeService_AuditEvents(t *testing.T) {
	ctx := context.Background()
	spy := newSpy()
	svc := service.NewRecipeService(memory.NewRecipeRepo(), spy, nil)

	created, err := svc.Create(ctx, service.CreateRecipeParams{
		WorkspaceID: "ws_1", UserID: "usr_1", Name: "Thumb", SourceKind: "image",
		Recipe: json.RawMessage(imageResizeRecipe),
	})
	if err != nil {
		t.Fatal(err)
	}
	other := mustCreateRecipe(t, svc, "ws_1", "Other", "image", imageResizeRecipe)

	newName := "Thumbnail"
	if _, err = svc.Update(ctx, service.UpdateRecipeParams{
		WorkspaceID: "ws_1", UserID: "usr_2", ID: created.ID, Name: &newName,
		Recipe: json.RawMessage(`{"version":1,"steps":[{"op":"encode","format":"png"}]}`),
	}); err != nil {
		t.Fatal(err)
	}

	// No-op and failed updates are not recorded.
	same := "Thumbnail"
	if _, err = svc.Update(ctx, service.UpdateRecipeParams{
		WorkspaceID: "ws_1", UserID: "usr_2", ID: created.ID, Name: &same,
	}); err != nil {
		t.Fatal(err)
	}
	taken := "other"
	if _, err = svc.Update(ctx, service.UpdateRecipeParams{
		WorkspaceID: "ws_1", UserID: "usr_2", ID: other.ID, Name: &taken,
	}); err != nil {
		t.Fatalf("renaming to own name differing in case should succeed: %v", err)
	}
	if _, err = svc.Update(ctx, service.UpdateRecipeParams{
		WorkspaceID: "ws_1", UserID: "usr_2", ID: other.ID, Name: &newName,
	}); err == nil {
		t.Fatal("expected name conflict")
	}

	// Failed deletes are not recorded.
	_ = svc.Delete(ctx, service.DeleteRecipeParams{WorkspaceID: "ws_1", UserID: "usr_3", ID: "builtin:tiktok"})
	_ = svc.Delete(ctx, service.DeleteRecipeParams{WorkspaceID: "ws_2", UserID: "usr_3", ID: created.ID})
	if err = svc.Delete(
		ctx,
		service.DeleteRecipeParams{WorkspaceID: "ws_1", UserID: "usr_3", ID: created.ID},
	); err != nil {
		t.Fatal(err)
	}

	events := spy.workspaceEvents()
	got := make([]string, len(events))
	for i, e := range events {
		got[i] = e.EventType
	}
	want := []string{
		audit.EventRecipeCreated, // Thumb
		audit.EventRecipeCreated, // Other
		audit.EventRecipeUpdated, // Thumb → Thumbnail + recipe
		audit.EventRecipeUpdated, // Other → other
		audit.EventRecipeDeleted,
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}

	assertRecipeEventDetails(t, events, created.ID)
}

// assertRecipeEventDetails checks the envelope and payloads of the events
// recorded by TestRecipeService_AuditEvents.
func assertRecipeEventDetails(t *testing.T, events []audit.WorkspaceEvent, createdID string) {
	t.Helper()
	for _, e := range events {
		if e.WorkspaceID != "ws_1" || e.EntityType != audit.EntityTypeRecipe || e.ActorType != audit.ActorTypeUser {
			t.Errorf("unexpected event envelope: %+v", e)
		}
	}
	if e := events[0]; e.EntityID != createdID || *e.UserID != "usr_1" {
		t.Errorf("create event = %+v", e)
	}
	if p, ok := events[0].Payload.(audit.RecipeCreatedPayload); !ok || p.Name != "Thumb" || p.SourceKind != "image" {
		t.Errorf("create payload = %#v", events[0].Payload)
	}

	upd, ok := events[2].Payload.(audit.RecipeUpdatedPayload)
	if !ok || upd.Name != "Thumbnail" || upd.BeforeName != "Thumb" ||
		len(upd.Changed) != 2 || upd.Changed[0] != "name" || upd.Changed[1] != "recipe" {
		t.Errorf("update payload = %#v", events[2].Payload)
	}
	if *events[2].UserID != "usr_2" {
		t.Errorf("update actor = %v", *events[2].UserID)
	}

	del := events[4]
	if del.EntityID != createdID || *del.UserID != "usr_3" {
		t.Errorf("delete event = %+v", del)
	}
	if p, isDel := del.Payload.(audit.RecipeDeletedPayload); !isDel || p.Name != "Thumbnail" {
		t.Errorf("delete payload = %#v", del.Payload)
	}
}

func TestRecipeService_AuditWithoutUserIsSystem(t *testing.T) {
	spy := newSpy()
	svc := service.NewRecipeService(memory.NewRecipeRepo(), spy, nil)
	if _, err := svc.Create(context.Background(), service.CreateRecipeParams{
		WorkspaceID: "ws_1", Name: "Auto", SourceKind: "image", Recipe: json.RawMessage(imageResizeRecipe),
	}); err != nil {
		t.Fatal(err)
	}
	e := spy.workspaceEvents()[0]
	if e.ActorType != audit.ActorTypeSystem || e.UserID != nil {
		t.Errorf("event = %+v, want system actor", e)
	}
}
