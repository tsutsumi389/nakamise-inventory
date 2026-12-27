package usecase

import (
	"context"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// List は在庫と履歴を返す。
type List struct{ Store Store }

func (u List) Stocks(ctx context.Context, shopID, after string, limit int32) ([]domain.Stock, error) {
	if err := authn.RequireShop(ctx, shopID); err != nil {
		return nil, err
	}
	return u.Store.ListStocks(ctx, shopID, after, limit)
}

func (u List) Movements(ctx context.Context, shopID, skuID, before string, limit int32) ([]domain.Movement, error) {
	if err := authn.RequireShop(ctx, shopID); err != nil {
		return nil, err
	}
	return u.Store.ListMovements(ctx, shopID, skuID, before, limit)
}

// Availability は販売できる数を返す。お客さまにも見せるため、店舗では絞らない。
func (u List) Availability(ctx context.Context, skuIDs []string) (map[string]int64, error) {
	return u.Store.Availability(ctx, skuIDs)
}
