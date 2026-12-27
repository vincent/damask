package assetquery_test

import (
	"testing"
	"time"

	"damask/server/internal/assetquery"
	"damask/server/internal/service"
)

func TestBuild(t *testing.T) {
	lp, err := assetquery.Build("ws", assetquery.Input{
		Q: "logo", Tags: " Brand, Hero ", FolderID: "root", ProjectID: "p1", Mime: "image/", Sort: "size_desc",
	}, 25)
	if err != nil {
		t.Fatal(err)
	}
	if lp.WorkspaceID != "ws" || lp.Limit != 25 || lp.SearchQuery != "logo" {
		t.Fatalf("unexpected params: %+v", lp)
	}
	if len(lp.TagNames) != 2 || lp.TagNames[0] != "brand" || lp.TagNames[1] != "hero" {
		t.Fatalf("tags = %v", lp.TagNames)
	}
	if !lp.FolderIsRoot || lp.ProjectID == nil || *lp.ProjectID != "p1" || lp.FolderID != nil {
		t.Fatalf("folder filter = %+v", lp)
	}
	if lp.SortField != "size" || !lp.SortDesc || lp.MimePrefix == nil || *lp.MimePrefix != "image/" {
		t.Fatalf("sort/mime = %+v", lp)
	}
}

func TestBuild_RootRequiresProject(t *testing.T) {
	if _, err := assetquery.Build("ws", assetquery.Input{FolderID: "root"}, 10); err == nil {
		t.Fatal("expected error")
	}
}

func TestCursorRoundTrip(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	assets := []*service.AssetDTO{{ID: "a1", CreatedAt: created}, {ID: "a2", CreatedAt: created}}

	if assetquery.NextCursor(assets, 3, "") != nil {
		t.Fatal("short page must not produce a cursor")
	}
	c := assetquery.NextCursor(assets, 2, "")
	if c == nil {
		t.Fatal("full page must produce a cursor")
	}
	cv, err := assetquery.DecodeCursor(*c)
	if err != nil || cv.ID != "a2" || cv.Field != assetquery.CreatedAtField || cv.Value != "2026-01-02 03:04:05" {
		t.Fatalf("cursor = %+v err=%v", cv, err)
	}
	if _, err = assetquery.DecodeCursor("bm9waXBl"); err == nil {
		t.Fatal("malformed cursor must error, not panic")
	}
}

func TestBuildFieldFilters(t *testing.T) {
	out, err := assetquery.BuildFieldFilters([]service.FieldFilter{{Key: "status", Value: "x"}})
	if err != nil || out[0].Operator != "eq" {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if _, err = assetquery.BuildFieldFilters([]service.FieldFilter{{Key: "k", Operator: "nope"}}); err == nil {
		t.Fatal("expected invalid operator error")
	}
	if _, err = assetquery.BuildFieldFilters(make([]service.FieldFilter, 6)); err == nil {
		t.Fatal("expected too many filters error")
	}
}
