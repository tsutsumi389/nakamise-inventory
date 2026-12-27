package usecase

import (
	"context"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// ShipInTx は、発送した店舗の引当を、実際の在庫から減らす。発送の知らせを受けて使う。
func ShipInTx(ctx context.Context, tx Tx, reservationID, shopID string) error {
	r, err := tx.LockReservation(ctx, reservationID)
	if err != nil {
		return err
	}
	lines := r.Ship(shopID)
	if len(lines) == 0 {
		return nil
	}
	if err := moveAll(ctx, tx, lines, r.OrderID, (*domain.Stock).Ship); err != nil {
		return err
	}
	return tx.SaveReservation(ctx, r)
}

// ReturnInTx は、検品で販売できると分かった商品を在庫に戻す。検品の知らせを受けて使う。
func ReturnInTx(ctx context.Context, tx Tx, orderID string, lines []domain.Line) error {
	return moveAll(ctx, tx, lines, orderID, (*domain.Stock).Return)
}
