package usecase

import (
	"context"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// Release は引当を戻す。shopID を入れると、その店舗の明細だけを戻す。
type Release struct{ Store Store }

func (u Release) Do(ctx context.Context, id, shopID string) (r *domain.Reservation, err error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, err
	}
	err = u.Store.InTx(ctx, func(tx Tx) error {
		r, err = ReleaseInTx(ctx, tx, id, shopID)
		return err
	})
	return r, err
}

// ReleaseInTx は、受け取ったイベントの処理のように、すでにあるトランザクションの中で戻す。
func ReleaseInTx(ctx context.Context, tx Tx, id, shopID string) (*domain.Reservation, error) {
	r, err := tx.LockReservation(ctx, id)
	if err != nil {
		return nil, err
	}
	lines := r.Release(shopID)
	if len(lines) == 0 {
		return r, nil
	}
	return r, putBack(ctx, tx, r, lines, domain.Released)
}
