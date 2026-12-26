package publish

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
)

// Candidate is an asset selected for publishing in the current run.
type Candidate struct {
	AssetID string
	// Available is false when the asset is selected but its rendition cannot
	// be published yet (e.g. the chosen variant is still processing). The
	// existing remote copy, if any, is left untouched.
	Available   bool
	ContentHash string
	MetaHash    string
}

// Item is what was published for an asset by a previous run.
type Item struct {
	AssetID     string
	RemoteID    string
	RemoteURL   string
	ContentHash string
	MetaHash    string
}

// ActionKind is what a run must do for one asset.
type ActionKind string

const (
	// ActionCreate uploads an asset that has never been published.
	ActionCreate ActionKind = "create"
	// ActionReplace uploads a new file because the content changed. Most CMS
	// APIs (WordPress core included) cannot swap an attachment's file, so a
	// new item is created; the previous one is deleted only when the target
	// has delete_remote enabled, so posts that embed it keep working.
	ActionReplace ActionKind = "replace"
	// ActionUpdateMeta pushes changed metadata to the existing item.
	ActionUpdateMeta ActionKind = "update_meta"
	// ActionRemove deletes the remote copy of an asset that left the selection.
	ActionRemove ActionKind = "remove"
	// ActionSkip means nothing to do.
	ActionSkip ActionKind = "skip"
)

// Action is one step of a Plan.
type Action struct {
	Kind      ActionKind
	AssetID   string
	Candidate Candidate // zero for ActionRemove
	Previous  *Item     // nil for ActionCreate
}

// Plan diffs the current selection against previously published items.
// deleteRemote controls whether assets that left the selection are removed
// remotely; when false their mapping is kept, so re-adding the asset later
// reuses the existing remote item instead of uploading a duplicate.
// Actions are ordered by asset id for deterministic runs.
func Plan(candidates []Candidate, items []Item, deleteRemote bool) []Action {
	prev := make(map[string]Item, len(items))
	for _, it := range items {
		prev[it.AssetID] = it
	}
	seen := make(map[string]bool, len(candidates))
	actions := make([]Action, 0, len(candidates)+len(items))

	for _, c := range candidates {
		seen[c.AssetID] = true
		p, published := prev[c.AssetID]
		switch {
		case !c.Available:
			actions = append(actions, Action{Kind: ActionSkip, AssetID: c.AssetID, Candidate: c})
		case !published:
			actions = append(actions, Action{Kind: ActionCreate, AssetID: c.AssetID, Candidate: c})
		case p.ContentHash != c.ContentHash:
			actions = append(actions, Action{Kind: ActionReplace, AssetID: c.AssetID, Candidate: c, Previous: &p})
		case p.MetaHash != c.MetaHash:
			actions = append(actions, Action{Kind: ActionUpdateMeta, AssetID: c.AssetID, Candidate: c, Previous: &p})
		default:
			actions = append(actions, Action{Kind: ActionSkip, AssetID: c.AssetID, Candidate: c, Previous: &p})
		}
	}
	if deleteRemote {
		for _, it := range items {
			if !seen[it.AssetID] {
				actions = append(actions, Action{Kind: ActionRemove, AssetID: it.AssetID, Previous: &it})
			}
		}
	}
	sort.SliceStable(actions, func(i, j int) bool { return actions[i].AssetID < actions[j].AssetID })
	return actions
}

func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
