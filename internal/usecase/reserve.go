package usecase

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

// Reserve は、注文の全明細をまとめて引き当てる。
type Reserve struct{ Store Store }

type ReserveInput struct {
	OrderID string
	Lines   []domain.Line
	TTL     time.Duration
	Key     string
}

// Shortage は足りなかったSKU。
type Shortage struct {
	SKUID     string
	Requested int64
	Available int64
}

// Do は、1つでも足りなければ何も引き当てず、足りないSKUを返す。
func (u Reserve) Do(ctx context.Context, in ReserveInput) (*domain.Reservation, []Shortage, error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, nil, err
	}
	if n := utf8.RuneCountInString(in.Key); n < 1 || n > 100 {
		return nil, nil, ErrInvalidKey
	}
	r, err := domain.NewReservation(uuid.NewV7().String(), in.OrderID, in.Key, in.Lines, in.TTL, time.Now())
	if err != nil {
		return nil, nil, err
	}
	var shortages []Shortage
	err = u.Store.InTx(ctx, func(tx Tx) error {
		stocks, err := tx.LockStocks(ctx, r.SKUIDs())
		if err != nil {
			return err
		}
		// 占有した後に調べるので、同時に送り直されても二重に引き当てない。
		done, found, err := tx.FindReservation(ctx, in.Key)
		if err != nil {
			return err
		}
		if found {
			if !done.SameRequest(r) {
				return domain.ErrKeyReused
			}
			r = done
			return nil
		}
		moves := make([]domain.Movement, len(r.Lines))
		for i, l := range r.Lines {
			s := stocks[l.SKUID]
			if s == nil || s.ShopID != l.ShopID {
				return domain.ErrStockNotFound
			}
			m, err := s.Reserve(l.Quantity)
			if errors.Is(err, domain.ErrInsufficient) {
				shortages = append(shortages, Shortage{SKUID: l.SKUID, Requested: l.Quantity, Available: s.Available()})
				continue
			}
			if err != nil {
				return err
			}
			m.Reference = r.OrderID
			moves[i] = m
		}
		if len(shortages) > 0 {
			return nil // まだ何も保存していない
		}
		if err := tx.InsertReservation(ctx, r); err != nil {
			return err
		}
		for i, l := range r.Lines {
			if err := tx.SaveStock(ctx, stocks[l.SKUID], moves[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(shortages) > 0 {
		return nil, shortages, err
	}
	return r, nil, nil
}
