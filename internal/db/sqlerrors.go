package db

import "database/sql"

// ErrNoRows is returned by a single-row query that matched nothing. It is
// [sql.ErrNoRows], re-exported so packages outside the data layer can test for
// it without importing database/sql (see docs/layer-refactoring/04-data-layer-boundaries.md).
var ErrNoRows = sql.ErrNoRows

// NullString is [sql.NullString], re-exported for the same reason as [ErrNoRows].
type NullString = sql.NullString
