package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"

	"damask/server/internal/apperr"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/ingress"
	"damask/server/internal/publish"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/variantkey"
)

const publishTestSecret = "test-secret-key-must-be-32chars!!"

// fakeRemote records what a connector was asked to do.
type fakeRemote struct {
	mu         sync.Mutex
	next       int
	media      map[string]fakeMedia
	deleted    []string
	failFor    string // filename that fails to upload
	authFail   bool
	deleteFail bool
}

type fakeMedia struct {
	filename string
	body     string
	meta     publish.Meta
}

type fakeFactory struct{ remote *fakeRemote }

func (f fakeFactory) New(raw []byte) (publish.Connector, error) {
	var cfg map[string]string
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg["site_url"] == "" {
		return nil, fmt.Errorf("%w: site_url required", publish.ErrInvalidConfig)
	}
	return f.remote, nil
}

func (fakeFactory) Destination(raw []byte) (string, error) {
	var cfg map[string]string
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg["site_url"] == "" {
		return "", fmt.Errorf("%w: site_url required", publish.ErrInvalidConfig)
	}
	return cfg["site_url"], nil
}

func (fakeFactory) Describe(raw []byte) (map[string]string, error) {
	var cfg map[string]string
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	return map[string]string{"site_url": cfg["site_url"]}, nil
}

func (r *fakeRemote) Validate(context.Context) error {
	if r.authFail {
		return fmt.Errorf("%w: nope", publish.ErrUnauthorized)
	}
	return nil
}

func (r *fakeRemote) Create(ctx context.Context, m publish.Media, meta publish.Meta) (publish.Remote, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if m.Filename == r.failFor {
		return publish.Remote{}, errors.New("unsupported file type")
	}
	rc, err := m.Open(ctx)
	if err != nil {
		return publish.Remote{}, err
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	r.next++
	id := strconv.Itoa(r.next)
	r.media[id] = fakeMedia{filename: m.Filename, body: string(body), meta: meta}
	return publish.Remote{ID: id, URL: "https://cms.test/" + id}, nil
}

func (r *fakeRemote) UpdateMeta(_ context.Context, id string, meta publish.Meta) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.media[id]
	m.meta = meta
	r.media[id] = m
	return nil
}

func (r *fakeRemote) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleteFail {
		return errors.New("remote unavailable")
	}
	delete(r.media, id)
	r.deleted = append(r.deleted, id)
	return nil
}

// capturingQueue records enqueued jobs instead of running them.
type capturingQueue struct {
	mu   sync.Mutex
	jobs []string
	// cancelOnEnqueue, when set, simulates the caller's request being
	// cancelled while the job is being enqueued.
	cancelOnEnqueue context.CancelFunc
}

func (q *capturingQueue) Register(string, queue.HandlerFunc) {}
func (q *capturingQueue) Start(context.Context)              {}
func (q *capturingQueue) Stop()                              {}
func (q *capturingQueue) Enqueue(ctx context.Context, _, _, payload string) (dbgen.Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.cancelOnEnqueue != nil {
		q.cancelOnEnqueue()
		return dbgen.Job{}, ctx.Err()
	}
	q.jobs = append(q.jobs, payload)
	return dbgen.Job{}, nil
}

type publishEnv struct {
	*sqliteTestEnv

	svc       service.PublishService
	remote    *fakeRemote
	queue     *capturingQueue
	stor      storage.Storage
	projectID string
}

func (e *publishEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.database.Writer.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("seed %q: %v", q, err)
	}
}

// addAsset seeds an asset with one current version stored at key "orig/<id>".
func (e *publishEnv) addAsset(t *testing.T, id, filename, folderID, body string) {
	t.Helper()
	var folder any
	if folderID != "" {
		folder = folderID
	}
	versionID := id + "_v1"
	e.exec(
		t,
		`INSERT INTO assets (id, workspace_id, project_id, folder_id, original_filename, storage_key, mime_type, size)
		VALUES (?, ?, ?, ?, ?, ?, 'image/jpeg', ?)`,
		id,
		e.workspaceID,
		e.projectID,
		folder,
		filename,
		"orig/"+id,
		len(body),
	)
	e.exec(
		t,
		`INSERT INTO asset_versions (id, asset_id, workspace_id, version_num, storage_key, content_hash, mime_type, size, is_current)
		VALUES (?, ?, ?, 1, ?, ?, 'image/jpeg', ?, 1)`,
		versionID,
		id,
		e.workspaceID,
		"orig/"+id,
		"hash_"+body,
		len(body),
	)
	e.exec(t, `UPDATE assets SET current_version_id = ? WHERE id = ?`, versionID, id)
	if err := e.stor.Put(context.Background(), "orig/"+id, bytes.NewReader([]byte(body))); err != nil {
		t.Fatal(err)
	}
}

// replaceFile simulates a new version upload with different content.
func (e *publishEnv) replaceFile(t *testing.T, id, body string) {
	t.Helper()
	versionID := id + "_v2"
	e.exec(t, `UPDATE asset_versions SET is_current = 0 WHERE asset_id = ?`, id)
	e.exec(
		t,
		`INSERT INTO asset_versions (id, asset_id, workspace_id, version_num, storage_key, content_hash, mime_type, size, is_current)
		VALUES (?, ?, ?, 2, ?, ?, 'image/jpeg', ?, 1)`,
		versionID,
		id,
		e.workspaceID,
		"orig/"+id+"/v2",
		"hash_"+body,
		len(body),
	)
	e.exec(t, `UPDATE assets SET current_version_id = ? WHERE id = ?`, versionID, id)
	if err := e.stor.Put(context.Background(), "orig/"+id+"/v2", bytes.NewReader([]byte(body))); err != nil {
		t.Fatal(err)
	}
}

func newPublishEnv(t *testing.T) *publishEnv {
	t.Helper()
	base := newSQLiteEnv(t)
	stor, err := storage.NewAferoMemoryStorage()
	if err != nil {
		t.Fatal(err)
	}
	remote := &fakeRemote{media: map[string]fakeMedia{}}
	q := &capturingQueue{}
	svc := service.NewPublishService(service.PublishServiceDeps{
		Repo:        reposqlc.NewPublishRepo(base.database),
		Projects:    reposqlc.NewProjectRepo(base.database),
		Folders:     reposqlc.NewFolderRepo(base.database),
		Collections: reposqlc.NewCollectionRepo(base.database),
		Storage:     stor,
		Queue:       q,
		Registry:    publish.Registry{"wordpress": fakeFactory{remote: remote}},
		AppSecret:   publishTestSecret,
	})
	e := &publishEnv{sqliteTestEnv: base, svc: svc, remote: remote, queue: q, stor: stor, projectID: "proj_1"}
	e.exec(t, `INSERT INTO projects (id, workspace_id, name) VALUES (?, ?, 'Site')`, e.projectID, e.workspaceID)
	return e
}

// runOnce triggers a manual run and executes it synchronously.
func (e *publishEnv) runOnce(t *testing.T, targetID string) *service.PublishRunDTO {
	t.Helper()
	ctx := context.Background()
	run, err := e.svc.Trigger(ctx, e.workspaceID, e.userID, targetID)
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	if chkErr := e.svc.ExecuteRun(ctx, e.workspaceID, targetID, run.ID); chkErr != nil {
		t.Fatalf("execute: %v", chkErr)
	}
	got, err := e.svc.GetRun(ctx, e.workspaceID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *publishEnv) createTarget(t *testing.T, p service.PublishTargetParams) *service.PublishTargetDTO {
	t.Helper()
	p.ProjectID = e.projectID
	p.TargetType = "wordpress"
	if p.TargetConfig == nil {
		p.TargetConfig = json.RawMessage(`{"site_url":"https://cms.test","application_password":"s3cret"}`)
	}
	if p.Label == "" {
		p.Label = "Blog"
	}
	p.Enabled = true
	dto, err := e.svc.Create(context.Background(), e.workspaceID, e.userID, p)
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	return dto
}

func TestPublish_IncrementalSync(t *testing.T) {
	e := newPublishEnv(t)
	e.exec(
		t,
		`INSERT INTO field_definitions (id, workspace_id, scope, name, key, field_type) VALUES ('fd_alt', ?, 'asset', 'Alt', 'alt', 'text')`,
		e.workspaceID,
	)
	e.addAsset(t, "a1", "hero.jpg", "", "one")
	e.addAsset(t, "a2", "logo.jpg", "", "two")
	e.exec(
		t,
		`INSERT INTO asset_field_values (id, asset_id, field_id, value_text) VALUES ('v1', 'a1', 'fd_alt', 'A hero')`,
	)

	target := e.createTarget(t, service.PublishTargetParams{
		FieldMap:     map[string]string{"alt_text": "alt"},
		DeleteRemote: true,
	})
	if target.Target["site_url"] != "https://cms.test" {
		t.Fatalf("expected described site_url, got %v", target.Target)
	}

	run := e.runOnce(t, target.ID)
	if run.Status != "done" || run.Counts.Created != 2 || run.Counts.Failed != 0 {
		t.Fatalf("first run: %+v (error %v)", run.Counts, run.Error)
	}
	hero := e.remote.media["1"]
	// Title is unmapped, so it is left to WordPress (never overwritten).
	if hero.filename != "hero.jpg" || hero.body != "one" || hero.meta.Title != nil ||
		hero.meta.AltText == nil || *hero.meta.AltText != "A hero" || hero.meta.Caption != nil {
		t.Fatalf("unexpected published media %+v", hero)
	}

	// Nothing changed: everything is skipped.
	if run = e.runOnce(t, target.ID); run.Counts.Skipped != 2 || run.Counts.Created+run.Counts.Updated != 0 {
		t.Fatalf("idempotent run: %+v", run.Counts)
	}

	// Metadata change → update in place; file change → new media, old deleted;
	// asset removed → remote deleted.
	e.exec(t, `UPDATE asset_field_values SET value_text = 'New alt' WHERE id = 'v1'`)
	e.replaceFile(t, "a2", "two-v2")
	e.addAsset(t, "a3", "new.jpg", "", "three")
	run = e.runOnce(t, target.ID)
	if run.Counts.Created != 1 || run.Counts.Updated != 2 || run.Counts.Failed != 0 {
		t.Fatalf("change run: %+v (error %v)", run.Counts, run.Error)
	}
	if got := e.remote.media["1"].meta.AltText; got == nil || *got != "New alt" {
		t.Fatalf("alt text not updated: %v", got)
	}
	if _, still := e.remote.media["2"]; still {
		t.Fatal("replaced media should be deleted when delete_remote is on")
	}

	e.exec(t, `UPDATE assets SET current_version_id = NULL WHERE id = 'a3'`)
	e.exec(t, `DELETE FROM assets WHERE id = 'a3'`) // versions cascade
	if run = e.runOnce(t, target.ID); run.Counts.Deleted != 1 {
		t.Fatalf("delete run: %+v", run.Counts)
	}
	items, err := e.svc.ListItems(context.Background(), e.workspaceID, target.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("items: %v %+v", err, items)
	}
}

func TestPublish_SelectionAndRendition(t *testing.T) {
	e := newPublishEnv(t)
	e.exec(
		t,
		`INSERT INTO folders (id, workspace_id, project_id, name) VALUES ('f_root', ?, ?, 'Web')`,
		e.workspaceID,
		e.projectID,
	)
	e.exec(
		t,
		`INSERT INTO folders (id, workspace_id, project_id, parent_id, name) VALUES ('f_sub', ?, ?, 'f_root', 'Heroes')`,
		e.workspaceID,
		e.projectID,
	)
	e.addAsset(t, "in_root", "root.jpg", "f_root", "r")
	e.addAsset(t, "in_sub", "sub.jpg", "f_sub", "s")
	e.addAsset(t, "outside", "out.jpg", "", "o")

	params := `{"width":1200}`
	key := variantkey.Key("image_resize", &params)
	e.exec(
		t,
		`INSERT INTO variants (id, workspace_id, asset_version_id, type, storage_key, transform_params, status, content_hash)
		VALUES ('var1', ?, 'in_root_v1', 'image_resize', 'var/root.webp', ?, 'ready', 'vh1')`,
		e.workspaceID,
		params,
	)
	if err := e.stor.Put(context.Background(), "var/root.webp", strings.NewReader("small")); err != nil {
		t.Fatal(err)
	}

	renditions, err := e.svc.ListRenditions(context.Background(), e.workspaceID, e.projectID)
	if err != nil || len(renditions) != 2 || renditions[1].Key != key || renditions[1].Count != 1 {
		t.Fatalf("renditions: %v %+v", err, renditions)
	}

	target := e.createTarget(t, service.PublishTargetParams{
		SelectionType: "folder", SelectionValue: "f_root", Rendition: key,
	})
	run := e.runOnce(t, target.ID)
	// in_root has the variant; in_sub is in a subfolder but lacks it (skipped);
	// outside is not selected at all.
	if run.Counts.Created != 1 || run.Counts.Skipped != 1 || run.Counts.Total != 2 {
		t.Fatalf("run: %+v (error %v)", run.Counts, run.Error)
	}
	if m := e.remote.media["1"]; m.body != "small" || m.filename != "root-image_resize.webp" {
		t.Fatalf("expected the variant to be published, got %+v", m)
	}

	if _, chkErr := e.svc.Create(context.Background(), e.workspaceID, e.userID, service.PublishTargetParams{
		ProjectID: e.projectID, Label: "x", TargetType: "wordpress",
		TargetConfig:  json.RawMessage(`{"site_url":"https://cms.test"}`),
		SelectionType: "folder", SelectionValue: "missing",
	}); !errors.Is(chkErr, apperr.ErrInvalidInput) {
		t.Fatalf("unknown folder: got %v, want ErrInvalidInput", chkErr)
	}
}

func TestPublish_SafetyAndFailures(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	e.exec(t, `INSERT INTO tags (id, workspace_id, name) VALUES ('t1', ?, 'web')`, e.workspaceID)
	e.addAsset(t, "a1", "ok.jpg", "", "1")
	e.addAsset(t, "a2", "bad.psd", "", "2")
	e.exec(t, `INSERT INTO asset_tags (asset_id, tag_id) VALUES ('a1', 't1'), ('a2', 't1')`)

	target := e.createTarget(t, service.PublishTargetParams{
		SelectionType: "tag", SelectionValue: "web", DeleteRemote: true,
	})

	e.remote.failFor = "bad.psd"
	run := e.runOnce(t, target.ID)
	if run.Status != "done" || run.Counts.Created != 1 || run.Counts.Failed != 1 || run.Error == nil ||
		!strings.Contains(*run.Error, "unsupported file type") {
		t.Fatalf("partial run: %+v error=%v", run.Counts, run.Error)
	}
	got, _ := e.svc.Get(ctx, e.workspaceID, target.ID)
	if got.LastRunStatus == nil || *got.LastRunStatus != "partial" {
		t.Fatalf("target status = %v, want partial", got.LastRunStatus)
	}

	// Removing the tag from everything must not wipe the remote library.
	e.exec(t, `DELETE FROM asset_tags`)
	if run = e.runOnce(t, target.ID); run.Counts.Deleted != 0 || len(e.remote.deleted) != 0 {
		t.Fatalf("empty selection deleted remote media: %+v", run.Counts)
	}

	// Credentials rejected: the run fails as a whole.
	e.remote.authFail = true
	if run = e.runOnce(t, target.ID); run.Status != "failed" {
		t.Fatalf("auth failure: status %s", run.Status)
	}

	// Only one active run per target.
	if _, err := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("second trigger: got %v, want ErrConflict", err)
	}
}

func TestPublish_UpdateKeepsSecrets(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})

	updated, err := e.svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
		Label:        "Renamed",
		TargetConfig: json.RawMessage(`{"site_url":"https://cms.test","application_password":""}`),
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Label != "Renamed" || updated.Target["site_url"] != "https://cms.test" {
		t.Fatalf("unexpected %+v", updated)
	}
	for k, v := range updated.Target {
		if strings.Contains(v, "s3cret") {
			t.Fatalf("secret leaked via %s", k)
		}
	}
	// Encrypted at rest, and the omitted password kept its stored value.
	var stored string
	if scanErr := e.database.Reader.QueryRowContext(ctx,
		`SELECT target_config FROM publish_targets WHERE id = ?`, target.ID).Scan(&stored); scanErr != nil {
		t.Fatal(scanErr)
	}
	if strings.Contains(stored, "s3cret") {
		t.Fatal("target config must be encrypted at rest")
	}
	plain, decErr := ingress.DecryptConfig(publishTestSecret, stored)
	if decErr != nil {
		t.Fatal(decErr)
	}
	var cfg map[string]string
	if jsonErr := json.Unmarshal(plain, &cfg); jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if cfg["application_password"] != "s3cret" || cfg["site_url"] != "https://cms.test" {
		t.Fatalf("merged config = %v", cfg)
	}

	tests := []struct {
		name string
		p    service.PublishTargetParams
	}{
		{"bad rendition", service.PublishTargetParams{Label: "x", Rendition: "../etc"}},
		{"bad field map key", service.PublishTargetParams{Label: "x", FieldMap: map[string]string{"author": "a"}}},
		{"after_quiet without minutes", service.PublishTargetParams{Label: "x", ScheduleType: "after_quiet"}},
		{"tag without value", service.PublishTargetParams{Label: "x", SelectionType: "tag"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, chkErr := e.svc.Update(
				ctx,
				e.workspaceID,
				target.ID,
				tt.p,
			); !errors.Is(
				chkErr,
				apperr.ErrInvalidInput,
			) {
				t.Fatalf("got %v, want ErrInvalidInput", chkErr)
			}
		})
	}
}

func TestPublish_EnqueueDue(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	e.addAsset(t, "a1", "x.jpg", "", "1")
	quiet := int64(5)
	target := e.createTarget(t, service.PublishTargetParams{ScheduleType: "after_quiet", QuietMinutes: &quiet})

	// Recently updated: still within the quiet period.
	if n, err := e.svc.EnqueueDue(ctx); err != nil || n != 0 {
		t.Fatalf("within quiet period: n=%d err=%v", n, err)
	}

	e.exec(t, `UPDATE assets SET updated_at = datetime('now', '-10 minutes')`)
	if n, err := e.svc.EnqueueDue(ctx); err != nil || n != 1 {
		t.Fatalf("due: n=%d err=%v", n, err)
	}
	if n, _ := e.svc.EnqueueDue(ctx); n != 0 {
		t.Fatalf("a pending run must block re-enqueueing, got %d", n)
	}
	if len(e.queue.jobs) != 1 || !strings.Contains(e.queue.jobs[0], target.ID) {
		t.Fatalf("unexpected jobs %v", e.queue.jobs)
	}

	// Just ran: not due again until quiet_minutes have passed. Check that the
	// Go-written timestamp is parseable by SQLite, otherwise "not due" would
	// hold for the wrong reason (datetime(NULL) comparisons are false).
	var parsed *string
	if err := e.database.Reader.QueryRowContext(
		ctx,
		`SELECT datetime(last_run_at) FROM publish_targets WHERE id = ?`,
		target.ID,
	).Scan(&parsed); err != nil || parsed == nil {
		t.Fatalf("last_run_at not parseable by SQLite: %v", err)
	}
	var p service.PublishRunPayload
	if err := json.Unmarshal([]byte(e.queue.jobs[0]), &p); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ExecuteRun(ctx, e.workspaceID, p.PublishTargetID, p.PublishRunID); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.svc.EnqueueDue(ctx); n != 0 {
		t.Fatalf("a target that just ran must wait quiet_minutes, got %d", n)
	}
	e.exec(t, `UPDATE publish_targets SET last_run_at = datetime('now', '-6 minutes')`)
	if n, _ := e.svc.EnqueueDue(ctx); n != 1 {
		t.Fatalf("periodic re-sync after quiet_minutes: got %d", n)
	}
}

func TestPublish_UpdateDestinationChange(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})
	update := func(cfg string) error {
		_, err := e.svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
			Label: "Blog", TargetConfig: json.RawMessage(cfg), Enabled: true,
		})
		return err
	}

	// The stored password must never follow the target to another site.
	if err := update(`{"site_url":"https://other.test","application_password":""}`); !errors.Is(
		err, apperr.ErrInvalidInput) {
		t.Fatalf("new site with stored password: got %v, want ErrInvalidInput", err)
	}
	// Nothing published yet: moving with fresh credentials is fine.
	if err := update(`{"site_url":"https://other.test","application_password":"fresh"}`); err != nil {
		t.Fatalf("new site with fresh password: %v", err)
	}

	// Once published, mappings belong to the site: moving is refused.
	e.addAsset(t, "a1", "one.jpg", "", "one")
	if run := e.runOnce(t, target.ID); run.Counts.Created != 1 {
		t.Fatalf("publish: %+v", run.Counts)
	}
	if err := update(`{"site_url":"https://third.test","application_password":"fresh2"}`); !errors.Is(
		err, apperr.ErrConflict) {
		t.Fatalf("moving a published target: got %v, want ErrConflict", err)
	}
	// Same site, new password still works.
	if err := update(`{"site_url":"https://other.test","application_password":"rotated"}`); err != nil {
		t.Fatalf("rotate password: %v", err)
	}
}

// racingPublishRepo admits a run against the old site between the service's
// destination pre-check and the guarded update, as a concurrent Trigger or
// the scheduler could.
type racingPublishRepo struct {
	repository.PublishRepository

	runID string
}

func (r *racingPublishRepo) UpdateTargetMovingSite(
	ctx context.Context,
	t repository.PublishTarget,
	readConfig string,
) (repository.PublishTarget, error) {
	if _, err := r.CreateRun(ctx, repository.PublishRun{
		ID: r.runID, PublishTargetID: t.ID, WorkspaceID: t.WorkspaceID, Status: "pending",
	}); err != nil {
		return repository.PublishTarget{}, err
	}
	return r.PublishRepository.UpdateTargetMovingSite(ctx, t, readConfig)
}

func TestPublish_DestinationChangeRacesRunAdmission(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})
	svc := service.NewPublishService(service.PublishServiceDeps{
		Repo:        &racingPublishRepo{PublishRepository: reposqlc.NewPublishRepo(e.database), runID: "run_race"},
		Projects:    reposqlc.NewProjectRepo(e.database),
		Folders:     reposqlc.NewFolderRepo(e.database),
		Collections: reposqlc.NewCollectionRepo(e.database),
		Storage:     e.stor,
		Queue:       e.queue,
		Registry:    publish.Registry{"wordpress": fakeFactory{remote: e.remote}},
		AppSecret:   publishTestSecret,
	})

	_, err := svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
		Label:        "Blog",
		TargetConfig: json.RawMessage(`{"site_url":"https://other.test","application_password":"fresh"}`),
		Enabled:      true,
	})
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("move while a run was admitted: got %v, want ErrConflict", err)
	}
	// The admitted run still sees the site it was admitted for.
	var stored string
	if scanErr := e.database.Reader.QueryRowContext(ctx,
		`SELECT target_config FROM publish_targets WHERE id = ?`, target.ID).Scan(&stored); scanErr != nil {
		t.Fatal(scanErr)
	}
	plain, decErr := ingress.DecryptConfig(publishTestSecret, stored)
	if decErr != nil {
		t.Fatal(decErr)
	}
	if !strings.Contains(string(plain), "https://cms.test") {
		t.Fatalf("target moved under an admitted run: %s", plain)
	}

	// A plain edit (same site) is not guarded by runs.
	if _, editErr := svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
		Label: "Renamed", Enabled: true,
	}); editErr != nil {
		t.Fatalf("same-site edit: %v", editErr)
	}
	// A missing target is still not found, not a conflict.
	repo := reposqlc.NewPublishRepo(e.database)
	if _, missErr := repo.UpdateTargetMovingSite(ctx, repository.PublishTarget{
		ID: "missing", WorkspaceID: e.workspaceID,
	}, ""); !errors.Is(missErr, apperr.ErrNotFound) {
		t.Fatalf("missing target: got %v, want ErrNotFound", missErr)
	}
}

// interleavingPublishRepo runs before() just ahead of the plain target
// save, simulating another request that commits in between.
type interleavingPublishRepo struct {
	repository.PublishRepository

	before func()
}

func (r *interleavingPublishRepo) UpdateTarget(
	ctx context.Context,
	t repository.PublishTarget,
	readConfig string,
) (repository.PublishTarget, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.PublishRepository.UpdateTarget(ctx, t, readConfig)
}

// A label edit that read the target before a site move must not write the
// old site back over the move.
func TestPublish_StaleEditCannotRestoreOldSite(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})
	repo := &interleavingPublishRepo{PublishRepository: reposqlc.NewPublishRepo(e.database)}
	svc := service.NewPublishService(service.PublishServiceDeps{
		Repo:        repo,
		Projects:    reposqlc.NewProjectRepo(e.database),
		Folders:     reposqlc.NewFolderRepo(e.database),
		Collections: reposqlc.NewCollectionRepo(e.database),
		Storage:     e.stor,
		Queue:       e.queue,
		Registry:    publish.Registry{"wordpress": fakeFactory{remote: e.remote}},
		AppSecret:   publishTestSecret,
	})
	repo.before = func() {
		if _, err := e.svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
			Label:        "Blog",
			TargetConfig: json.RawMessage(`{"site_url":"https://other.test","application_password":"fresh"}`),
			Enabled:      true,
		}); err != nil {
			t.Errorf("concurrent move: %v", err)
		}
	}

	_, err := svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{Label: "Renamed", Enabled: true})
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("stale label edit: got %v, want ErrConflict", err)
	}
	got, err := e.svc.Get(ctx, e.workspaceID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != "Blog" || got.Target["site_url"] != "https://other.test" {
		t.Fatalf("target after stale edit: label %q, site %q", got.Label, got.Target["site_url"])
	}
	// A fresh edit (re-read after the move) goes through.
	if _, freshErr := svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
		Label: "Renamed", Enabled: true,
	}); freshErr != nil {
		t.Fatalf("fresh edit: %v", freshErr)
	}
}

func TestPublish_ReplacedMediaDeletionIsRetried(t *testing.T) {
	e := newPublishEnv(t)
	e.addAsset(t, "a1", "one.jpg", "", "one")
	target := e.createTarget(t, service.PublishTargetParams{DeleteRemote: true})
	if run := e.runOnce(t, target.ID); run.Counts.Created != 1 {
		t.Fatalf("first run: %+v", run.Counts)
	}

	// The file changes but the old media cannot be deleted right now.
	e.replaceFile(t, "a1", "one-v2")
	e.remote.deleteFail = true
	if run := e.runOnce(t, target.ID); run.Counts.Updated != 1 || run.Counts.Failed != 1 {
		t.Fatalf("replace run: %+v", run.Counts)
	}
	if _, still := e.remote.media["1"]; !still {
		t.Fatal("old media should still exist after a failed delete")
	}

	// Nothing else changed, yet the next run still removes the old media.
	e.remote.deleteFail = false
	run := e.runOnce(t, target.ID)
	if run.Counts.Deleted != 1 || run.Counts.Skipped != 1 {
		t.Fatalf("retry run: %+v", run.Counts)
	}
	if _, still := e.remote.media["1"]; still {
		t.Fatal("pending delete was not retried")
	}
	if run = e.runOnce(t, target.ID); run.Counts.Deleted != 0 {
		t.Fatalf("pending delete should be cleared once confirmed: %+v", run.Counts)
	}
}

func TestPublish_RunAdmissionAndRecovery(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	e.addAsset(t, "a1", "one.jpg", "", "one")
	target := e.createTarget(t, service.PublishTargetParams{})

	// A redelivered job must not execute a run a second time.
	run := e.runOnce(t, target.ID)
	if err := e.svc.ExecuteRun(ctx, e.workspaceID, target.ID, run.ID); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if len(e.remote.media) != 1 {
		t.Fatalf("redelivered run uploaded again: %d media", len(e.remote.media))
	}

	// A run whose worker died stays "running" and blocks the target until the
	// scheduler closes it as stale.
	stuck, err := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE publish_runs SET status = 'running', started_at = datetime('now', '-3 hours') WHERE id = ?`,
		stuck.ID)
	if _, trigErr := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID); !errors.Is(trigErr, apperr.ErrConflict) {
		t.Fatalf("trigger while stuck: got %v, want ErrConflict", trigErr)
	}
	if _, dueErr := e.svc.EnqueueDue(ctx); dueErr != nil {
		t.Fatal(dueErr)
	}
	got, err := e.svc.GetRun(ctx, e.workspaceID, stuck.ID)
	if err != nil || got.Status != "failed" {
		t.Fatalf("stale run: %v %+v", err, got)
	}
	// The target reports the failure instead of the outcome before it.
	tgt, err := e.svc.Get(ctx, e.workspaceID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tgt.LastRunStatus == nil || *tgt.LastRunStatus != "failed" || tgt.LastError == nil {
		t.Fatalf("target after reaping: status %v, error %v", tgt.LastRunStatus, tgt.LastError)
	}
	if _, trigErr := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID); trigErr != nil {
		t.Fatalf("trigger after recovery: %v", trigErr)
	}
}

// Reaping a stale run must not overwrite the outcome of a newer run.
func TestPublish_StaleRunKeepsNewerOutcome(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})
	e.exec(t, `INSERT INTO publish_runs (id, publish_target_id, workspace_id, status, started_at, created_at)
		VALUES ('run_old', ?, ?, 'running', datetime('now', '-3 hours'), datetime('now', '-3 hours'))`,
		target.ID, e.workspaceID)
	e.exec(t, `INSERT INTO publish_runs (id, publish_target_id, workspace_id, status, created_at, completed_at)
		VALUES ('run_new', ?, ?, 'done', datetime('now', '-1 hours'), datetime('now', '-1 hours'))`,
		target.ID, e.workspaceID)
	e.exec(t, `UPDATE publish_targets SET last_run_status = 'ok', last_error = NULL WHERE id = ?`, target.ID)

	if _, err := e.svc.EnqueueDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.GetRun(ctx, e.workspaceID, "run_old"); err != nil || got.Status != "failed" {
		t.Fatalf("stale run: %v %+v", err, got)
	}
	tgt, err := e.svc.Get(ctx, e.workspaceID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tgt.LastRunStatus == nil || *tgt.LastRunStatus != "ok" || tgt.LastError != nil {
		t.Fatalf("newer outcome overwritten: status %v, error %v", tgt.LastRunStatus, tgt.LastError)
	}
}

// A pending delete outlives its mapping (the asset was removed after a
// failed cleanup); it still pins the target to its site.
func TestPublish_PendingDeletePinsDestination(t *testing.T) {
	ctx := context.Background()
	e := newPublishEnv(t)
	e.addAsset(t, "a1", "one.jpg", "", "one")
	target := e.createTarget(t, service.PublishTargetParams{DeleteRemote: true})
	e.runOnce(t, target.ID)
	e.replaceFile(t, "a1", "one-v2")
	e.remote.deleteFail = true
	e.runOnce(t, target.ID) // old media 1 is now a pending delete
	e.exec(t, `DELETE FROM publish_items WHERE publish_target_id = ?`, target.ID)

	_, err := e.svc.Update(ctx, e.workspaceID, target.ID, service.PublishTargetParams{
		Label:        "Blog",
		TargetConfig: json.RawMessage(`{"site_url":"https://other.test","application_password":"fresh"}`),
		Enabled:      true,
	})
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("site change with a pending delete: got %v, want ErrConflict", err)
	}
}

// If recording the replacement fails, the old media must not be queued for
// deletion: the mapping still points at it.
func TestPublish_ReplaceIsAtomic(t *testing.T) {
	e := newPublishEnv(t)
	e.addAsset(t, "a1", "one.jpg", "", "one")
	target := e.createTarget(t, service.PublishTargetParams{DeleteRemote: true})
	if run := e.runOnce(t, target.ID); run.Counts.Created != 1 {
		t.Fatalf("first run: %+v", run.Counts)
	}

	// The file changes, but the mapping write fails.
	e.replaceFile(t, "a1", "one-v2")
	e.exec(t, `CREATE TRIGGER fail_item_update BEFORE UPDATE ON publish_items
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	if run := e.runOnce(t, target.ID); run.Counts.Failed != 1 {
		t.Fatalf("replace run: %+v", run.Counts)
	}
	e.exec(t, `DROP TRIGGER fail_item_update`)

	var pending int
	if err := e.database.Reader.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM publish_pending_deletes`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("old media queued for deletion although the mapping still points at it (%d pending)", pending)
	}

	// The asset returns to the published content: the next run skips it and
	// the media it maps to must still exist.
	e.exec(t, `UPDATE asset_versions SET is_current = CASE id WHEN 'a1_v1' THEN 1 ELSE 0 END WHERE asset_id = 'a1'`)
	e.exec(t, `UPDATE assets SET current_version_id = 'a1_v1' WHERE id = 'a1'`)
	if run := e.runOnce(t, target.ID); run.Counts.Skipped != 1 || run.Counts.Deleted != 0 {
		t.Fatalf("revert run: %+v", run.Counts)
	}
	if _, ok := e.remote.media["1"]; !ok {
		t.Fatal("mapped media was deleted")
	}
}

// A run whose job could not be enqueued (here: the request was cancelled
// mid-enqueue) must be closed, or it would block the target as "pending".
func TestPublish_UnqueuedRunIsClosed(t *testing.T) {
	e := newPublishEnv(t)
	target := e.createTarget(t, service.PublishTargetParams{})

	ctx, cancel := context.WithCancel(context.Background())
	e.queue.cancelOnEnqueue = cancel
	if _, err := e.svc.Trigger(ctx, e.workspaceID, e.userID, target.ID); err == nil {
		t.Fatal("trigger should fail when the job cannot be enqueued")
	}
	e.queue.cancelOnEnqueue = nil

	var status string
	if err := e.database.Reader.QueryRowContext(context.Background(),
		`SELECT status FROM publish_runs WHERE publish_target_id = ?`, target.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "failed" {
		t.Fatalf("unqueued run status = %q, want failed", status)
	}
	if _, err := e.svc.Trigger(context.Background(), e.workspaceID, e.userID, target.ID); err != nil {
		t.Fatalf("target still blocked after a failed enqueue: %v", err)
	}
}
