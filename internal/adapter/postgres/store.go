// Package postgres は在庫と引当を PostgreSQL に保存する。
package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	inventoryv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1"
	"github.com/tsutsumi389/nakamise-service-kit/audit"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	kitpg "github.com/tsutsumi389/nakamise-service-kit/postgres"

	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/postgres/sqlcgen"
	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
	"github.com/tsutsumi389/nakamise-inventory/internal/usecase"
)

// Store は usecase.Store の実装。
type Store struct {
	pool   *pgxpool.Pool
	outbox *event.Outbox
}

func NewStore(pool *pgxpool.Pool, outbox *event.Outbox) *Store {
	return &Store{pool: pool, outbox: outbox}
}

func (s *Store) InTx(ctx context.Context, fn func(usecase.Tx) error) error {
	return kitpg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(s.WithTx(tx))
	})
}

// WithTx は、すでに始まっているトランザクションの中で使う usecase.Tx を返す。
func (s *Store) WithTx(tx pgx.Tx) usecase.Tx {
	return &txStore{tx: tx, q: sqlcgen.New(tx), outbox: s.outbox}
}

func (s *Store) ListStocks(ctx context.Context, shopID, after string, limit int32) ([]domain.Stock, error) {
	rows, err := sqlcgen.New(s.pool).ListStocks(ctx, sqlcgen.ListStocksParams{ShopID: shopID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	res := make([]domain.Stock, len(rows))
	for i, r := range rows {
		res[i] = *toStock(r)
	}
	return res, nil
}

func (s *Store) ListMovements(ctx context.Context, shopID, skuID, before string, limit int32) ([]domain.Movement, error) {
	rows, err := sqlcgen.New(s.pool).ListMovements(ctx, sqlcgen.ListMovementsParams{ShopID: shopID, SkuID: skuID, Before: before, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	res := make([]domain.Movement, len(rows))
	for i, r := range rows {
		res[i] = domain.Movement{
			ID: r.ID, SKUID: r.SkuID, Kind: domain.MovementKind(r.Kind), OnHandDelta: r.OnHandDelta, ReservedDelta: r.ReservedDelta,
			Reference: r.Reference, Note: r.Note, OccurredAt: r.OccurredAt,
		}
	}
	return res, nil
}

func (s *Store) Availability(ctx context.Context, skuIDs []string) (map[string]int64, error) {
	rows, err := sqlcgen.New(s.pool).ListAvailability(ctx, skuIDs)
	if err != nil {
		return nil, err
	}
	res := make(map[string]int64, len(rows))
	for _, r := range rows {
		res[r.SkuID] = r.Available
	}
	return res, nil
}

type txStore struct {
	tx     pgx.Tx
	q      *sqlcgen.Queries
	outbox *event.Outbox
}

func (t *txStore) LockStocks(ctx context.Context, skuIDs []string) (map[string]*domain.Stock, error) {
	rows, err := t.q.LockStocks(ctx, skuIDs)
	if err != nil {
		return nil, err
	}
	res := make(map[string]*domain.Stock, len(rows))
	for _, r := range rows {
		res[r.SkuID] = toStock(r)
	}
	return res, nil
}

func (t *txStore) SaveStock(ctx context.Context, s *domain.Stock, m domain.Movement) error {
	if err := t.q.SaveStock(ctx, sqlcgen.SaveStockParams{SkuID: s.SKUID, OnHand: s.OnHand, Reserved: s.Reserved, Revision: s.Revision}); err != nil {
		return err
	}
	if err := t.q.InsertMovement(ctx, sqlcgen.InsertMovementParams{
		ID: uuid.NewV7().String(), ShopID: s.ShopID, SkuID: s.SKUID, Kind: string(m.Kind),
		OnHandDelta: m.OnHandDelta, ReservedDelta: m.ReservedDelta, Reference: m.Reference, Note: m.Note, IdempotencyKey: m.Key,
	}); err != nil {
		return err
	}
	return t.outbox.Add(ctx, t.tx, s.ShopID, time.Now(), &inventoryv1.StockChanged{SkuId: s.SKUID, Available: s.Available(), Revision: s.Revision})
}

func (t *txStore) FindMovement(ctx context.Context, shopID, key string) (domain.Movement, bool, error) {
	r, err := t.q.FindMovement(ctx, sqlcgen.FindMovementParams{ShopID: shopID, IdempotencyKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Movement{}, false, nil
	}
	return domain.Movement{SKUID: r.SkuID, Kind: domain.MovementKind(r.Kind)}, err == nil, err
}

func (t *txStore) Audit(ctx context.Context, s *domain.Stock, m domain.Movement) error {
	return audit.Record(ctx, t.tx, audit.Entry{ShopID: s.ShopID, Action: "stock." + string(m.Kind), Target: s.SKUID, Detail: map[string]any{
		"on_hand_before": s.OnHand - m.OnHandDelta, "on_hand_after": s.OnHand, "note": m.Note,
	}})
}

func (t *txStore) FindReservation(ctx context.Context, key string) (*domain.Reservation, bool, error) {
	r, err := t.q.GetReservationByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	res, err := t.withLines(ctx, r)
	return res, err == nil, err
}

func (t *txStore) InsertReservation(ctx context.Context, r *domain.Reservation) error {
	n, err := t.q.InsertReservation(ctx, sqlcgen.InsertReservationParams{
		ID: r.ID, OrderID: r.OrderID, IdempotencyKey: r.Key, Status: string(r.Status), ExpiresAt: r.ExpiresAt,
	})
	if err != nil {
		return err
	}
	if n == 0 { // 別のSKUの引当が、同じ鍵で同時に作られた
		return domain.ErrKeyReused
	}
	for _, l := range r.Lines {
		if err := t.q.InsertReservationLine(ctx, sqlcgen.InsertReservationLineParams{ReservationID: r.ID, SkuID: l.SKUID, ShopID: l.ShopID, Quantity: l.Quantity}); err != nil {
			return err
		}
	}
	return nil
}

func (t *txStore) LockReservation(ctx context.Context, id string) (*domain.Reservation, error) {
	r, err := t.q.LockReservation(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrReservationNotFound
	}
	if err != nil {
		return nil, err
	}
	return t.withLines(ctx, r)
}

func (t *txStore) LockExpired(ctx context.Context, now time.Time) (*domain.Reservation, error) {
	r, err := t.q.LockExpiredReservation(ctx, now)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return t.withLines(ctx, r)
}

func (t *txStore) SaveReservation(ctx context.Context, r *domain.Reservation) error {
	if err := t.q.SaveReservation(ctx, sqlcgen.SaveReservationParams{ID: r.ID, Status: string(r.Status)}); err != nil {
		return err
	}
	for _, l := range r.Lines {
		if err := t.q.SaveReservationLine(ctx, sqlcgen.SaveReservationLineParams{ReservationID: r.ID, SkuID: l.SKUID, Released: l.Released, Shipped: l.Shipped}); err != nil {
			return err
		}
	}
	return nil
}

func (t *txStore) withLines(ctx context.Context, r sqlcgen.Reservation) (*domain.Reservation, error) {
	lines, err := t.q.ListReservationLines(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	res := &domain.Reservation{ID: r.ID, OrderID: r.OrderID, Key: r.IdempotencyKey, Status: domain.Status(r.Status), ExpiresAt: r.ExpiresAt}
	for _, l := range lines {
		res.Lines = append(res.Lines, domain.Line{ShopID: l.ShopID, SKUID: l.SkuID, Quantity: l.Quantity, Released: l.Released, Shipped: l.Shipped})
	}
	return res, nil
}

func toStock(r sqlcgen.Stock) *domain.Stock {
	return &domain.Stock{SKUID: r.SkuID, ShopID: r.ShopID, Code: r.SkuCode, Name: r.Name, OnHand: r.OnHand, Reserved: r.Reserved, Revision: r.Revision}
}
