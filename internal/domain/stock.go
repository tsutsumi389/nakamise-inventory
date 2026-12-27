// Package domain は業務ルールだけを持つ。DBや通信のことは知らず、標準ライブラリだけを使う。
package domain

import (
	"errors"
	"time"
)

const maxQuantity = 1_000_000

var (
	ErrInvalidQuantity = errors.New("数量は1から100万までです")
	ErrInvalidCount    = errors.New("数えた数は0から100万までです")
	ErrCountBelowHeld  = errors.New("数えた数が、注文のために引き当てた数より少ないです。先に注文を取り消してください")
	ErrTooMany         = errors.New("在庫数が上限を超えます")
	ErrInsufficient    = errors.New("在庫が足りません")
	ErrStockNotFound   = errors.New("SKUが見つかりません。商品の登録直後は、少し待ってからやり直してください")
	ErrKeyReused       = errors.New("同じ idempotency_key が別の内容で使われています")
)

// MovementKind は在庫が動いた理由。
type MovementKind string

const (
	Received MovementKind = "received"
	Counted  MovementKind = "counted"
	Reserved MovementKind = "reserved"
	Released MovementKind = "released"
	Expired  MovementKind = "expired"
	Shipped  MovementKind = "shipped"
	Returned MovementKind = "returned"
)

// Movement は在庫の1回の動き。
type Movement struct {
	ID            string
	SKUID         string
	Kind          MovementKind
	OnHandDelta   int64
	ReservedDelta int64
	Reference     string // 引当、発送、返品では注文のID
	Note          string
	Key           string // 入荷と棚卸の二重登録を防ぐ鍵
	OccurredAt    time.Time
}

// Stock は1つのSKUの在庫。
type Stock struct {
	SKUID    string
	ShopID   string
	Code     string
	Name     string
	OnHand   int64
	Reserved int64
	Revision int64
}

// Available は販売できる数。
func (s *Stock) Available() int64 { return s.OnHand - s.Reserved }

// Receive は入荷した数を足す。
func (s *Stock) Receive(n int64) (Movement, error) {
	if n < 1 || n > maxQuantity {
		return Movement{}, ErrInvalidQuantity
	}
	if s.OnHand+n > maxQuantity {
		return Movement{}, ErrTooMany
	}
	return s.move(Received, n, 0), nil
}

// Count は棚卸で数えた数に合わせる。
func (s *Stock) Count(counted int64) (Movement, error) {
	if counted < 0 || counted > maxQuantity {
		return Movement{}, ErrInvalidCount
	}
	if counted < s.Reserved {
		return Movement{}, ErrCountBelowHeld
	}
	return s.move(Counted, counted-s.OnHand, 0), nil
}

// Reserve は注文のために確保する。
func (s *Stock) Reserve(n int64) (Movement, error) {
	if n < 1 || n > maxQuantity {
		return Movement{}, ErrInvalidQuantity
	}
	if n > s.Available() {
		return Movement{}, ErrInsufficient
	}
	return s.move(Reserved, 0, n), nil
}

// Release は確保した分を戻す。
func (s *Stock) Release(n int64, kind MovementKind) (Movement, error) {
	if n < 1 || n > s.Reserved {
		return Movement{}, errors.New("戻す数が、引き当てた数を超えています")
	}
	return s.move(kind, 0, -n), nil
}

// Ship は、確保した分を倉庫から出す。販売できる数は変わらない。
func (s *Stock) Ship(n int64) (Movement, error) {
	if n < 1 || n > s.Reserved {
		return Movement{}, errors.New("発送する数が、引き当てた数を超えています")
	}
	return s.move(Shipped, -n, -n), nil
}

// Return は、返品された商品を販売できる在庫に戻す。
func (s *Stock) Return(n int64) (Movement, error) {
	if n < 1 || n > maxQuantity {
		return Movement{}, ErrInvalidQuantity
	}
	return s.move(Returned, n, 0), nil
}

func (s *Stock) move(kind MovementKind, onHand, reserved int64) Movement {
	s.OnHand += onHand
	s.Reserved += reserved
	s.Revision++
	return Movement{SKUID: s.SKUID, Kind: kind, OnHandDelta: onHand, ReservedDelta: reserved}
}
