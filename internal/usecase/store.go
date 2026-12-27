// Package usecase は、APIから呼ばれる操作と定期処理を1ファイルに1つずつ持つ。
package usecase

import (
	"context"
	"time"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// Store は在庫と引当の保存先。実装は adapter/postgres にある。
type Store interface {
	// InTx は fn を1つのトランザクションで実行する。
	InTx(ctx context.Context, fn func(Tx) error) error
	ListStocks(ctx context.Context, shopID, after string, limit int32) ([]domain.Stock, error)
	ListMovements(ctx context.Context, shopID, skuID, before string, limit int32) ([]domain.Movement, error)
	Availability(ctx context.Context, skuIDs []string) (map[string]int64, error)
}

// Tx はトランザクションの中でできること。引当、在庫の順に占有する。
type Tx interface {
	// LockStocks は在庫を占有して返す。登録のないSKUは結果に含めない。
	LockStocks(ctx context.Context, skuIDs []string) (map[string]*domain.Stock, error)
	// SaveStock は在庫と履歴を保存し、在庫が変わったイベントを送信予定に加える。
	SaveStock(ctx context.Context, s *domain.Stock, m domain.Movement) error
	// FindMovement は、入荷か棚卸の鍵が使用済みなら、その動きを返す。
	FindMovement(ctx context.Context, shopID, key string) (m domain.Movement, found bool, err error)
	// Audit は、店舗の人が在庫を変えたことを記録する。
	Audit(ctx context.Context, s *domain.Stock, m domain.Movement) error

	// FindReservation は、鍵が使用済みなら、その引当を返す。
	FindReservation(ctx context.Context, key string) (r *domain.Reservation, found bool, err error)
	InsertReservation(ctx context.Context, r *domain.Reservation) error
	// LockReservation は引当を占有して返す。なければ domain.ErrReservationNotFound を返す。
	LockReservation(ctx context.Context, id string) (*domain.Reservation, error)
	// LockExpired は、期限切れの引当を1件占有して返す。なければ nil を返す。
	LockExpired(ctx context.Context, now time.Time) (*domain.Reservation, error)
	SaveReservation(ctx context.Context, r *domain.Reservation) error
}

// putBack は、戻した明細の分だけ在庫を戻して保存する。
func putBack(ctx context.Context, tx Tx, r *domain.Reservation, lines []domain.Line, kind domain.MovementKind) error {
	if err := moveAll(ctx, tx, lines, r.OrderID, func(s *domain.Stock, n int64) (domain.Movement, error) { return s.Release(n, kind) }); err != nil {
		return err
	}
	return tx.SaveReservation(ctx, r)
}

// moveAll は、明細の在庫をまとめて占有し、1つずつ動かして保存する。
func moveAll(ctx context.Context, tx Tx, lines []domain.Line, orderID string, move func(*domain.Stock, int64) (domain.Movement, error)) error {
	ids := make([]string, len(lines))
	for i, l := range lines {
		ids[i] = l.SKUID
	}
	stocks, err := tx.LockStocks(ctx, ids)
	if err != nil {
		return err
	}
	for _, l := range lines {
		s, ok := stocks[l.SKUID]
		if !ok {
			return domain.ErrStockNotFound
		}
		m, err := move(s, l.Quantity)
		if err != nil {
			return err
		}
		m.Reference = orderID
		if err := tx.SaveStock(ctx, s, m); err != nil {
			return err
		}
	}
	return nil
}
