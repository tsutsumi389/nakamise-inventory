// Package event は、catalog のイベントを受けて、在庫を持つSKUを用意する。
package event

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/postgres/sqlcgen"
)

// Subscribe は、商品の変更を受ける処理を登録する。
// 新しいSKUは在庫0で作る。販売を終えたSKUも、在庫の記録は残す。
func Subscribe(s *event.Subscriber) {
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
}
