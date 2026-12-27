package usecase

import (
	"context"
	"time"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// Confirm は、注文の確定に合わせて引当の期限をなくす。
type Confirm struct{ Store Store }

func (u Confirm) Do(ctx context.Context, id string) (r *domain.Reservation, err error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, err
	}
	err = u.Store.InTx(ctx, func(tx Tx) error {
		if r, err = tx.LockReservation(ctx, id); err != nil {
			return err
		}
		if err := r.Confirm(time.Now()); err != nil {
			return err
		}
		return tx.SaveReservation(ctx, r)
	})
	return r, err
}
