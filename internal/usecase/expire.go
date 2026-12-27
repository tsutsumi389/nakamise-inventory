package usecase

import (
	"context"
	"log/slog"
	"time"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
)

const expireInterval = time.Second

// Expire は、期限の切れた引当を戻し続ける。複数台で動かしてもよい。
type Expire struct {
	Store Store
	Log   *slog.Logger
}

// Run は ctx が終わるまで動く。失敗しても止めず、次の回でやり直す。
func (u Expire) Run(ctx context.Context) error {
	for {
		found, err := u.one(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			u.Log.ErrorContext(ctx, "期限切れの引当を戻せませんでした。後でやり直します", "error", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(expireInterval):
		}
	}
}

// one は1件を戻す。1件ずつ確定し、在庫を占有する時間を短くする。
func (u Expire) one(ctx context.Context, now time.Time) (found bool, err error) {
	err = u.Store.InTx(ctx, func(tx Tx) error {
		r, err := tx.LockExpired(ctx, now)
		if err != nil || r == nil {
			return err
		}
		found = true
		return putBack(ctx, tx, r, r.Expire(now), domain.Expired)
	})
	return found, err
}
