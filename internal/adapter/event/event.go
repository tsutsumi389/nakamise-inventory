// Package event は、他のサービスのイベントを受けて、SKUの用意、引当の戻し、発送と返品の反映をする。
package event

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	fulfillmentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/fulfillment/v1"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/postgres"
	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/postgres/sqlcgen"
	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
	"github.com/tsutsumi389/nakamise-inventory/internal/usecase"
)

// Subscribe は、商品の変更、注文の取消、発送、返品の検品を受ける処理を登録する。
// 新しいSKUは在庫0で作る。販売を終えたSKUも、在庫の記録は残す。
func Subscribe(s *event.Subscriber, store *postgres.Store) {
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *catalogv1.ProductChanged) error {
		q := sqlcgen.New(tx)
		for _, k := range e.GetSkus() {
			if err := q.UpsertSku(ctx, sqlcgen.UpsertSkuParams{
				SkuID: k.GetId(), ShopID: m.ShopID, SkuCode: k.GetCode(),
				Name: strings.TrimSpace(e.GetContent().GetName() + " " + k.GetName()), ProductRevision: e.GetRevision(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.SellerOrderCanceled) error {
		if m.ShopID == "" { // 空のまま渡すと、他の店舗の引当まで戻してしまう
			return errors.New("取消のイベントに店舗がありません")
		}
		_, err := usecase.ReleaseInTx(ctx, store.WithTx(tx), e.GetReservationId(), m.ShopID)
		return err
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *fulfillmentv1.ShipmentShipped) error {
		return usecase.ShipInTx(ctx, store.WithTx(tx), e.GetReservationId(), m.ShopID)
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *fulfillmentv1.ReturnInspected) error {
		var lines []domain.Line
		for _, l := range e.GetLines() {
			if l.GetRestockQuantity() > 0 {
				lines = append(lines, domain.Line{ShopID: m.ShopID, SKUID: l.GetSkuId(), Quantity: l.GetRestockQuantity()})
			}
		}
		return usecase.ReturnInTx(ctx, store.WithTx(tx), e.GetOrderId(), lines)
	})
}
