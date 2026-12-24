package publish_test

import (
	"testing"

	"damask/server/internal/publish"
)

func TestPlan(t *testing.T) {
	items := []publish.Item{
		{AssetID: "same", RemoteID: "1", ContentHash: "c1", MetaHash: "m1"},
		{AssetID: "newfile", RemoteID: "2", ContentHash: "old", MetaHash: "m2"},
		{AssetID: "newmeta", RemoteID: "3", ContentHash: "c3", MetaHash: "old"},
		{AssetID: "gone", RemoteID: "4", ContentHash: "c4", MetaHash: "m4"},
		{AssetID: "pending", RemoteID: "5", ContentHash: "c5", MetaHash: "m5"},
	}
	candidates := []publish.Candidate{
		{AssetID: "same", Available: true, ContentHash: "c1", MetaHash: "m1"},
		{AssetID: "newfile", Available: true, ContentHash: "new", MetaHash: "m2"},
		{AssetID: "newmeta", Available: true, ContentHash: "c3", MetaHash: "new"},
		{AssetID: "fresh", Available: true, ContentHash: "c6", MetaHash: "m6"},
		{AssetID: "pending", Available: false},
	}

	tests := []struct {
		name         string
		deleteRemote bool
		want         map[string]publish.ActionKind
	}{
		{
			name:         "keep remote copies",
			deleteRemote: false,
			want: map[string]publish.ActionKind{
				"same":    publish.ActionSkip,
				"newfile": publish.ActionReplace,
				"newmeta": publish.ActionUpdateMeta,
				"fresh":   publish.ActionCreate,
				"pending": publish.ActionSkip,
			},
		},
		{
			name:         "delete remote copies",
			deleteRemote: true,
			want: map[string]publish.ActionKind{
				"same":    publish.ActionSkip,
				"newfile": publish.ActionReplace,
				"newmeta": publish.ActionUpdateMeta,
				"fresh":   publish.ActionCreate,
				"pending": publish.ActionSkip,
				"gone":    publish.ActionRemove,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actions := publish.Plan(candidates, items, tt.deleteRemote)
			if len(actions) != len(tt.want) {
				t.Fatalf("got %d actions, want %d: %+v", len(actions), len(tt.want), actions)
			}
			for i, a := range actions {
				if i > 0 && actions[i-1].AssetID > a.AssetID {
					t.Errorf("actions not sorted at %d", i)
				}
				if want := tt.want[a.AssetID]; a.Kind != want {
					t.Errorf("%s: kind = %s, want %s", a.AssetID, a.Kind, want)
				}
				if (a.Kind == publish.ActionReplace || a.Kind == publish.ActionRemove) && a.Previous == nil {
					t.Errorf("%s: %s needs the previous item", a.AssetID, a.Kind)
				}
			}
		})
	}
}

func TestMetaHashChangesWithMeta(t *testing.T) {
	y, z, empty := "y", "z", ""
	x := "x"
	a := publish.MetaHash(publish.Meta{Title: &x, AltText: &y})
	b := publish.MetaHash(publish.Meta{Title: &x, AltText: &z})
	if a == b || a != publish.MetaHash(publish.Meta{Title: &x, AltText: &y}) {
		t.Fatal("MetaHash must be deterministic and sensitive to every field")
	}
	if publish.MetaHash(publish.Meta{Title: &x}) == publish.MetaHash(publish.Meta{Title: &x, AltText: &empty}) {
		t.Fatal("an unmapped field and a mapped-but-empty field must hash differently")
	}
}
