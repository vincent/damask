package app

import (
	"context"

	"damask/server/internal/db"
	reposqlc "damask/server/internal/repository/sqlc"
)

// Stores groups every production repository constructed over one database.
// Splitting this out of Build keeps Build focused on wiring services together,
// and lets tests build the same repositories production does (see
// internal/testdb). It is also the production service.Transactor.
type Stores struct {
	reposqlc.Stores

	db *db.DB
}

// NewStores constructs every production repository over database.
func NewStores(database *db.DB) Stores {
	return Stores{Stores: reposqlc.NewStores(database), db: database}
}

// WithTx runs fn in one database transaction. The repositories passed to fn
// are built over that transaction (db.DB.InTx), so reads inside fn see its own
// writes and a returned error rolls everything back.
func (s Stores) WithTx(ctx context.Context, fn func(tx reposqlc.Stores) error) error {
	return s.db.InTx(ctx, func(tx *db.DB) error {
		return fn(reposqlc.NewStores(tx))
	})
}
