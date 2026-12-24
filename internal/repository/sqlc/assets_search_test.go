package reposqlc_test

import (
	"testing"

	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
)

func TestListSearch(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	_, err = d.Writer.ExecContext(t.Context(), `
		INSERT INTO workspaces (id, name) VALUES ('w', 'Test'), ('other', 'Other');
		INSERT INTO assets (id, workspace_id, original_filename, storage_key, mime_type, size) VALUES
			('1', 'w', 'poster-wide-v2.1.jpg', 'a', 'image/jpeg', 42),
			('2', 'w', 'poster blue wide.png', 'b', 'image/png', 42),
			('3', 'other', 'poster-wide.jpg', 'c', 'image/jpeg', 42),
			('4', 'w', 'prefixed --- two.gif', 'd', 'image/gif', 42);
		INSERT INTO assets_text_fts (asset_id, workspace_id, content) VALUES ('2', 'w', 'type:alpha-beta');
	`)
	if err != nil {
		t.Fatal(err)
	}

	repo := reposqlc.NewAssetRepo(d)
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"poster-wi", 1},
		{"poster-wide-v2.1.jpg", 1},
		{"poster wi", 2},
		{`"poster wide"`, 1},
		{`"poster""wide"`, 1},
		{`"poster""blue"`, 1},
		{`"poster""wide`, 2},
		{`"poster wide" jpg`, 1},
		{"type:alpha-be", 1},
		{"poster (blue)", 1},
		{`"poster`, 2},
		{"OR", 0},
		{"jpg OR png", 2},
		{"poster AND blue", 1},
		{"poster NOT blue", 1},
		{`poster "OR" blue`, 0},
		{"poster OR", 0},
		{"poster AND OR blue", 0},
		{"poster\x00blue", 1},
		{"---", 0},
		{"prefix", 1},
		{"prefix ---", 1},
		{"prefix --- (", 1},
		{"prefix NOT ---", 1},
		{`"`, 0},
		{"", 3},
	} {
		t.Run(tc.query, func(t *testing.T) {
			got, listErr := repo.List(t.Context(), repository.ListAssetsParams{
				WorkspaceID: "w", SearchQuery: tc.query, Limit: 10,
			})
			if listErr != nil {
				t.Fatal(listErr)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d matches, want %d", len(got), tc.want)
			}
		})
	}
}
