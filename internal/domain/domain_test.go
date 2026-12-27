package domain

import (
	"errors"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func TestStock(t *testing.T) {
	s := &Stock{SKUID: "x"}
	steps := []struct {
		name             string
		do               func() (Movement, error)
		want             error
		onHand, reserved int64
	}{
		{"入荷", func() (Movement, error) { return s.Receive(10) }, nil, 10, 0},
		{"0個の入荷", func() (Movement, error) { return s.Receive(0) }, ErrInvalidQuantity, 10, 0},
		{"上限を超える入荷", func() (Movement, error) { return s.Receive(maxQuantity) }, ErrTooMany, 10, 0},
		{"引当", func() (Movement, error) { return s.Reserve(7) }, nil, 10, 7},
		{"残りを超える引当", func() (Movement, error) { return s.Reserve(4) }, ErrInsufficient, 10, 7},
		{"引当より少ない棚卸", func() (Movement, error) { return s.Count(6) }, ErrCountBelowHeld, 10, 7},
		{"棚卸", func() (Movement, error) { return s.Count(8) }, nil, 8, 7},
		{"戻し", func() (Movement, error) { return s.Release(5, Released) }, nil, 8, 2},
	}
	for _, c := range steps {
		if _, err := c.do(); !errors.Is(err, c.want) || s.OnHand != c.onHand || s.Reserved != c.reserved {
			t.Fatalf("%s: got %v %+v", c.name, err, s)
		}
	}
	if _, err := s.Release(3, Released); err == nil {
		t.Fatal("引き当てた数を超えて戻せました")
	}
	if s.Revision != 4 {
		t.Fatalf("got revision %d", s.Revision)
	}
}

func hold(t *testing.T) *Reservation {
	t.Helper()
	r, err := NewReservation("r", "o", "k", []Line{{ShopID: "b", SKUID: "2", Quantity: 1}, {ShopID: "a", SKUID: "1", Quantity: 2}}, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNewReservation(t *testing.T) {
	line := Line{ShopID: "a", SKUID: "1", Quantity: 1}
	for name, c := range map[string]struct {
		order string
		lines []Line
		ttl   time.Duration
		want  error
	}{
		"正しい":    {"o", []Line{line}, 0, nil},
		"注文なし":   {"", []Line{line}, 0, ErrInvalidOrder},
		"明細なし":   {"o", nil, 0, ErrInvalidLines},
		"同じSKU":  {"o", []Line{line, line}, 0, ErrInvalidLines},
		"数量0":    {"o", []Line{{SKUID: "1"}}, 0, ErrInvalidQuantity},
		"短すぎる期限": {"o", []Line{line}, time.Second, ErrInvalidTTL},
	} {
		if _, err := NewReservation("r", c.order, "k", c.lines, c.ttl, now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestReservationConfirm(t *testing.T) {
	r := hold(t)
	if err := r.Confirm(r.ExpiresAt); !errors.Is(err, ErrReservationEnded) {
		t.Fatalf("期限ちょうどの確定: %v", err)
	}
	if err := r.Confirm(now); err != nil {
		t.Fatal(err)
	}
	if err := r.Confirm(r.ExpiresAt.Add(time.Hour)); err != nil {
		t.Fatalf("確定済みの再確定: %v", err)
	}
	if got := r.Expire(r.ExpiresAt.Add(time.Hour)); got != nil {
		t.Fatalf("確定済みが期限切れになりました: %v", got)
	}
}

func TestReservationRelease(t *testing.T) {
	r := hold(t)
	if err := r.Confirm(now); err != nil {
		t.Fatal(err)
	}
	if got := r.Release("a"); len(got) != 1 || got[0].SKUID != "1" || r.Status != StatusConfirmed {
		t.Fatalf("got %v %v", got, r.Status)
	}
	if got := r.Release("a"); got != nil {
		t.Fatalf("二重に戻しました: %v", got)
	}
	if got := r.Release(""); len(got) != 1 || r.Status != StatusReleased {
		t.Fatalf("got %v %v", got, r.Status)
	}
	if err := r.Confirm(now); !errors.Is(err, ErrReservationEnded) {
		t.Fatalf("got %v", err)
	}
}

func TestReservationExpire(t *testing.T) {
	r := hold(t)
	if got := r.Expire(now); got != nil {
		t.Fatalf("期限前に戻しました: %v", got)
	}
	if got := r.Expire(r.ExpiresAt); len(got) != 2 || r.Status != StatusExpired {
		t.Fatalf("got %v %v", got, r.Status)
	}
}
