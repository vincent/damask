// Package variantkey derives stable identifiers for variant definitions.
//
// A variant row belongs to one asset version, but when a new version is
// uploaded the rebuild job recreates every variant with the same type and
// transform params. The key "{type}-{paramsHash}" therefore identifies the
// same rendition across versions, which is what public embed URLs and CMS
// publishing need to stay stable.
package variantkey

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

const paramsHashLen = 8

// ParamsHash returns the first 8 hex chars of sha256 over the canonical
// (key-sorted) JSON of paramsJSON. Invalid JSON is hashed verbatim.
// This is the same hash used in variant storage keys.
func ParamsHash(paramsJSON string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(paramsJSON), &m); err != nil {
		h := sha256.Sum256([]byte(paramsJSON))
		return hex.EncodeToString(h[:])[:paramsHashLen]
	}
	b, _ := json.Marshal(sortedMap(m)) //nolint:errchkjson // map[string]any from Unmarshal always marshals
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:paramsHashLen]
}

// Key returns the version-independent key for a variant definition.
func Key(variantType string, transformParams *string) string {
	params := ""
	if transformParams != nil {
		params = *transformParams
	}
	return variantType + "-" + ParamsHash(params)
}

// sortedMap recursively rebuilds m with sorted keys so marshalling is deterministic.
func sortedMap(m map[string]any) map[string]any {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, len(m))
	for _, k := range keys {
		v := m[k]
		if sub, ok := v.(map[string]any); ok {
			v = sortedMap(sub)
		}
		out[k] = v
	}
	return out
}
