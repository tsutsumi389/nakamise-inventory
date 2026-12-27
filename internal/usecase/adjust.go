package usecase

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

var (
	ErrInvalidKey  = errors.New("idempotency_key は1から100文字です")
	ErrInvalidNote = errors.New("メモは500文字までです")
)

// Adjust は、店舗の人が在庫を変える。入荷と棚卸で使う。
type Adjust struct{ Store Store }

type AdjustInput struct {
	ShopID   string
	SKUID    string
	Quantity int64
	Note     string
	Key      string
}

// Receive は入荷した数を足す。
func (u Adjust) Receive(ctx context.Context, in AdjustInput) (*domain.Stock, error) {
	return u.do(ctx, in, domain.Received, (*domain.Stock).Receive)
}

// Count は棚卸で数えた数に合わせる。
func (u Adjust) Count(ctx context.Context, in AdjustInput) (*domain.Stock, error) {
	return u.do(ctx, in, domain.Counted, (*domain.Stock).Count)
}

func (u Adjust) do(ctx context.Context, in AdjustInput, kind domain.MovementKind, change func(*domain.Stock, int64) (domain.Movement, error)) (*domain.Stock, error) {
	if err := authn.RequireSeller(ctx, in.ShopID); err != nil {
		return nil, err
	}
	if n := utf8.RuneCountInString(in.Key); n < 1 || n > 100 {
		return nil, ErrInvalidKey
	}
	if utf8.RuneCountInString(in.Note) > 500 {
		return nil, ErrInvalidNote
	}
	var s *domain.Stock
	err := u.Store.InTx(ctx, func(tx Tx) error {
		stocks, err := tx.LockStocks(ctx, []string{in.SKUID})
		if err != nil {
			return err
		}
		s = stocks[in.SKUID]
		if s == nil || s.ShopID != in.ShopID {
			return domain.ErrStockNotFound
		}
		done, found, err := tx.FindMovement(ctx, in.ShopID, in.Key)
		if err != nil {
			return err
		}
		if found {
			if done.SKUID != in.SKUID || done.Kind != kind {
				return domain.ErrKeyReused
			}
			return nil // 送り直し。いまの在庫を返す
		}
		m, err := change(s, in.Quantity)
		if err != nil {
			return err
		}
		m.Note, m.Key = in.Note, in.Key
		if err := tx.SaveStock(ctx, s, m); err != nil {
			return err
		}
		return tx.Audit(ctx, s, m)
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}
