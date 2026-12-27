package service

import (
	"context"
	"errors"

	reposqlc "damask/server/internal/repository/sqlc"
)

// Transactor is the one way services run several repository calls atomically.
// fn's error rolls the transaction back and is returned; nil commits.
// Nested WithTx calls join the outer transaction.
type Transactor interface {
	WithTx(ctx context.Context, fn func(tx reposqlc.Stores) error) error
}

// errNoTransactor is returned when a service that needs a transaction was
// built without a Transactor (the dependency is optional in the
// variadic deps structs, so a missing wire would otherwise be a nil panic).
var errNoTransactor = errors.New("service: no Transactor configured")

// withTx runs fn in a transaction, or fails with errNoTransactor.
func withTx(ctx context.Context, tx Transactor, fn func(reposqlc.Stores) error) error {
	if tx == nil {
		return errNoTransactor
	}
	return tx.WithTx(ctx, fn)
}
