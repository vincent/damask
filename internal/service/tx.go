package service

import (
	"context"
	"errors"

	"damask/server/internal/repository"
)

// errNoTransactor is returned when a service that needs a transaction was
// built without a repository.Transactor (the dependency is optional in the
// variadic deps structs, so a missing wire would otherwise be a nil panic).
var errNoTransactor = errors.New("service: no repository.Transactor configured")

// withTx runs fn in a transaction, or fails with errNoTransactor.
func withTx(ctx context.Context, tx repository.Transactor, fn func(repository.Stores) error) error {
	if tx == nil {
		return errNoTransactor
	}
	return tx.WithTx(ctx, fn)
}
