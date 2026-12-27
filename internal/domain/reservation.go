package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	defaultTTL = 15 * time.Minute
	minTTL     = time.Minute
	maxTTL     = time.Hour
	maxLines   = 100
)

var (
	ErrInvalidOrder        = errors.New("注文のIDが必要です")
	ErrInvalidLines        = errors.New("明細は1から100件です。同じSKUは1回だけ入れてください")
	ErrInvalidTTL          = errors.New("期限は60秒から3600秒です")
	ErrReservationNotFound = errors.New("引当が見つかりません")
	ErrReservationEnded    = errors.New("引当は、期限切れか取消で終わっています")
)

// Status は引当の状態。
type Status string

const (
	StatusHeld      Status = "held"      // 期限つきで確保中
	StatusConfirmed Status = "confirmed" // 注文が確定した
	StatusReleased  Status = "released"  // すべて戻した
	StatusExpired   Status = "expired"   // 期限切れで戻した
)

// Line は引当の1明細。
type Line struct {
	ShopID   string
	SKUID    string
	Quantity int64
	Released bool // 在庫に戻した
	Shipped  bool // 発送した
}

// Reservation は、1つの注文のための引当。
type Reservation struct {
	ID        string
	OrderID   string
	Key       string
	Status    Status
	ExpiresAt time.Time
	Lines     []Line // SKUのIDの順
}

// NewReservation は引当を作る。在庫はまだ動かさない。
func NewReservation(id, orderID, key string, lines []Line, ttl time.Duration, now time.Time) (*Reservation, error) {
	if ttl == 0 {
		ttl = defaultTTL
	}
	switch {
	case orderID == "":
		return nil, ErrInvalidOrder
	case len(lines) == 0 || len(lines) > maxLines:
		return nil, ErrInvalidLines
	case ttl < minTTL || ttl > maxTTL:
		return nil, ErrInvalidTTL
	}
	lines = slices.Clone(lines)
	slices.SortFunc(lines, func(a, b Line) int { return strings.Compare(a.SKUID, b.SKUID) })
	for i, l := range lines {
		if l.Quantity < 1 || l.Quantity > maxQuantity {
			return nil, ErrInvalidQuantity
		}
		if i > 0 && lines[i-1].SKUID == l.SKUID {
			return nil, ErrInvalidLines
		}
	}
	return &Reservation{ID: id, OrderID: orderID, Key: key, Status: StatusHeld, ExpiresAt: now.Add(ttl), Lines: lines}, nil
}

// SameRequest は、同じ内容の申し込みかを返す。
func (r *Reservation) SameRequest(o *Reservation) bool {
	return r.OrderID == o.OrderID && slices.EqualFunc(r.Lines, o.Lines, func(a, b Line) bool {
		return a.ShopID == b.ShopID && a.SKUID == b.SKUID && a.Quantity == b.Quantity
	})
}

// SKUIDs は明細のSKUを返す。
func (r *Reservation) SKUIDs() []string {
	ids := make([]string, len(r.Lines))
	for i, l := range r.Lines {
		ids[i] = l.SKUID
	}
	return ids
}

// Confirm は引当を確定する。確定済みなら何もしない。
// 期限を過ぎていれば、まだ戻す処理が動いていなくても失敗する。
func (r *Reservation) Confirm(now time.Time) error {
	switch {
	case r.Status == StatusConfirmed:
		return nil
	case r.Status != StatusHeld || !now.Before(r.ExpiresAt):
		return ErrReservationEnded
	}
	r.Status = StatusConfirmed
	return nil
}

// Release は明細を戻し、在庫に戻すべき明細を返す。shopID が空なら全部を戻す。
// 戻し済みの明細は返さないので、何度呼んでもよい。
func (r *Reservation) Release(shopID string) []Line {
	return r.release(shopID, StatusReleased)
}

// Expire は期限切れの引当を戻す。
func (r *Reservation) Expire(now time.Time) []Line {
	if r.Status != StatusHeld || now.Before(r.ExpiresAt) {
		return nil
	}
	return r.release("", StatusExpired)
}

func (r *Reservation) release(shopID string, end Status) []Line {
	var released []Line
	remaining := false
	for i := range r.Lines {
		l := &r.Lines[i]
		if l.Released {
			continue
		}
		if l.Shipped {
			remaining = true
			continue
		}
		if shopID != "" && l.ShopID != shopID {
			remaining = true
			continue
		}
		l.Released = true
		released = append(released, *l)
	}
	if len(released) > 0 && !remaining {
		r.Status = end
	}
	return released
}

// Ship は、その店舗の明細を発送したことにし、在庫から減らすべき明細を返す。
// 発送済みか戻し済みの明細は返さないので、何度呼んでもよい。
func (r *Reservation) Ship(shopID string) []Line {
	var shipped []Line
	for i := range r.Lines {
		if l := &r.Lines[i]; l.ShopID == shopID && !l.Released && !l.Shipped {
			l.Shipped = true
			shipped = append(shipped, *l)
		}
	}
	return shipped
}
