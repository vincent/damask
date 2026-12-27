package reposqlc

import "damask/server/internal/db"

// rawDB is the raw-SQL handle repositories that bypass dbgen use. It is
// [db.Querier]: the pool on a normal [db.DB], the open transaction on a
// tx-scoped one, so the same code runs in both.
type rawDB = db.Querier
