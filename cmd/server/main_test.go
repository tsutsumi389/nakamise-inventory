package main

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	fulfillmentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/fulfillment/v1"
	inventoryv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1/inventoryv1connect"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"
	"google.golang.org/protobuf/proto"

	"github.com/tsutsumi389/nakamise-inventory/db"
)

type env struct {
	t   *testing.T
	app *app.App
	url string
}

func start(t *testing.T) *env {
	a, url := testkit.Serve(t, db.Migrations(), setup)
	return &env{t, a, url}
}

func (e *env) as(p authn.Principal) inventoryv1connect.InventoryServiceClient {
	return inventoryv1connect.NewInventoryServiceClient(http.DefaultClient, e.url, testkit.As(p))
}

func (e *env) seller(shop string) inventoryv1connect.InventoryServiceClient {
	return e.as(authn.Principal{Subject: "seller-" + shop, Kind: authn.KindSeller, ShopIDs: []string{shop}})
}

func (e *env) order() inventoryv1connect.InventoryServiceClient {
	return e.as(authn.Principal{Subject: "order", Kind: authn.KindService})
}

// sku は catalog の代わりに商品のイベントを出し、n 個を入荷する。
func (e *env) sku(shop string, n int64) string {
	e.t.Helper()
	ctx, id := e.t.Context(), uuid.NewV7().String()
	e.productChanged(shop, id, "茶碗", 1)
	testkit.Eventually(e.t, "SKUの登録", func() bool { return e.count(`SELECT count(*) FROM stocks WHERE sku_id = '`+id+`'`) == 1 })
	if n > 0 {
		if _, err := e.seller(shop).ReceiveStock(ctx, connect.NewRequest(&inventoryv1.ReceiveStockRequest{ShopId: shop, SkuId: id, Quantity: n, IdempotencyKey: id})); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

func (e *env) productChanged(shop, sku, name string, revision int64) {
	e.t.Helper()
	ctx := e.t.Context()
	if err := postgres.InTx(ctx, e.app.DB, func(tx pgx.Tx) error {
		return event.NewOutbox("catalog").Add(ctx, tx, shop, time.Now(), &catalogv1.ProductChanged{
			Revision: revision, Content: &catalogv1.ProductContent{Name: name}, Skus: []*catalogv1.Sku{{Id: sku, Code: "C", Name: "白"}},
		})
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) count(q string) (n int) {
	e.t.Helper()
	if err := e.app.DB.QueryRow(e.t.Context(), q).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) available(sku string) int64 {
	e.t.Helper()
	res, err := e.as(authn.Principal{Subject: "m", Kind: authn.KindMember}).BatchGetAvailability(e.t.Context(), connect.NewRequest(&inventoryv1.BatchGetAvailabilityRequest{SkuIds: []string{sku}}))
	if err != nil || len(res.Msg.GetAvailabilities()) != 1 {
		e.t.Fatalf("got %v %v", res, err)
	}
	return res.Msg.GetAvailabilities()[0].GetAvailable()
}

func (e *env) reserve(key string, lines ...*inventoryv1.ReserveLine) (*inventoryv1.ReserveStockResponse, error) {
	res, err := e.order().ReserveStock(e.t.Context(), connect.NewRequest(&inventoryv1.ReserveStockRequest{OrderId: "order-" + key, Lines: lines, IdempotencyKey: key}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func line(shop, sku string, n int64) *inventoryv1.ReserveLine {
	return &inventoryv1.ReserveLine{ShopId: shop, SkuId: sku, Quantity: n}
}

func wantCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != want {
		t.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

func TestReceiveAndCount(t *testing.T) {
	e := start(t)
	ctx, sku := t.Context(), e.sku("a", 10)
	// 送り直しでは増えない。
	again := &inventoryv1.ReceiveStockRequest{ShopId: "a", SkuId: sku, Quantity: 10, IdempotencyKey: sku}
	if res, err := e.seller("a").ReceiveStock(ctx, connect.NewRequest(again)); err != nil || res.Msg.GetStock().GetOnHand() != 10 {
		t.Fatalf("got %v %v", res, err)
	}
	_, err := e.seller("a").CountStock(ctx, connect.NewRequest(&inventoryv1.CountStockRequest{ShopId: "a", SkuId: sku, Counted: 1, IdempotencyKey: sku}))
	wantCode(t, "入荷の鍵を棚卸に使う", err, connect.CodeAlreadyExists)
	if _, err := e.reserve("r", line("a", sku, 4)); err != nil {
		t.Fatal(err)
	}
	_, err = e.seller("a").CountStock(ctx, connect.NewRequest(&inventoryv1.CountStockRequest{ShopId: "a", SkuId: sku, Counted: 3, IdempotencyKey: "c1"}))
	wantCode(t, "引当より少ない棚卸", err, connect.CodeFailedPrecondition)
	if res, err := e.seller("a").CountStock(ctx, connect.NewRequest(&inventoryv1.CountStockRequest{ShopId: "a", SkuId: sku, Counted: 7, Note: "破損", IdempotencyKey: "c2"})); err != nil || res.Msg.GetStock().GetAvailable() != 3 {
		t.Fatalf("got %v %v", res, err)
	}
	moves, err := e.seller("a").ListStockMovements(ctx, connect.NewRequest(&inventoryv1.ListStockMovementsRequest{ShopId: "a", SkuId: sku}))
	if err != nil || len(moves.Msg.GetMovements()) != 3 || moves.Msg.GetMovements()[0].GetOnHandDelta() != -3 || moves.Msg.GetMovements()[1].GetReference() != "order-r" {
		t.Fatalf("got %v %v", moves, err)
	}
	if n := e.count(`SELECT count(*) FROM kit.audit_log WHERE actor_id = 'seller-a'`); n != 2 {
		t.Fatalf("操作の記録が %d 件です", n)
	}
}

func TestNoOversellUnderConcurrency(t *testing.T) {
	e := start(t)
	x, y := e.sku("a", 20), e.sku("b", 20)
	var ok, short atomic.Int32
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			// 明細の順番を入れ替えても、互いを待ち続けない。
			lines := []*inventoryv1.ReserveLine{line("a", x, 1), line("b", y, 1)}
			if i%2 == 0 {
				lines[0], lines[1] = lines[1], lines[0]
			}
			res, err := e.reserve(fmt.Sprint("k", i), lines...)
			switch {
			case err != nil:
				t.Error(err)
			case res.GetReservation() != nil:
				ok.Add(1)
			case len(res.GetShortages()) == 2:
				short.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 20 || short.Load() != 40 || e.available(x) != 0 || e.available(y) != 0 {
		t.Fatalf("成功 %d、不足 %d、残り %d と %d", ok.Load(), short.Load(), e.available(x), e.available(y))
	}
}

func TestReserveIsAllOrNothing(t *testing.T) {
	e := start(t)
	x, y := e.sku("a", 5), e.sku("b", 1)
	res, err := e.reserve("k", line("a", x, 2), line("b", y, 2))
	if err != nil || res.GetReservation() != nil || len(res.GetShortages()) != 1 || res.GetShortages()[0].GetSkuId() != y || res.GetShortages()[0].GetAvailable() != 1 {
		t.Fatalf("got %v %v", res, err)
	}
	if e.available(x) != 5 {
		t.Fatal("片方だけ引き当てられました")
	}
	// 足りなかった鍵は、数を直してもう一度使える。
	if res, err = e.reserve("k", line("a", x, 2), line("b", y, 1)); err != nil || res.GetReservation() == nil {
		t.Fatalf("got %v %v", res, err)
	}
	_, err = e.reserve("k", line("a", x, 1))
	wantCode(t, "同じ鍵で別の内容", err, connect.CodeAlreadyExists)
	_, err = e.reserve("k2", line("b", x, 1))
	wantCode(t, "店舗とSKUの組が違う", err, connect.CodeNotFound)
}

func TestSameKeyConcurrently(t *testing.T) {
	e := start(t)
	x := e.sku("a", 10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if res, err := e.reserve("same", line("a", x, 1)); err != nil || res.GetReservation() == nil {
				t.Errorf("got %v %v", res, err)
			}
		})
	}
	wg.Wait()
	if n := e.available(x); n != 9 {
		t.Fatalf("二重に引き当てました: 残り %d", n)
	}
}

func TestConfirmAndRelease(t *testing.T) {
	e := start(t)
	ctx := t.Context()
	x, y := e.sku("a", 5), e.sku("b", 5)
	res, err := e.reserve("k", line("a", x, 2), line("b", y, 3))
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetReservation().GetId()
	if _, err := e.order().ConfirmReservation(ctx, connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: id})); err != nil {
		t.Fatal(err)
	}
	for range 2 { // 二重に戻さない
		got, err := e.order().ReleaseReservation(ctx, connect.NewRequest(&inventoryv1.ReleaseReservationRequest{ReservationId: id, ShopId: "a"}))
		if err != nil || got.Msg.GetReservation().GetStatus() != inventoryv1.ReservationStatus_RESERVATION_STATUS_CONFIRMED {
			t.Fatalf("got %v %v", got, err)
		}
	}
	if e.available(x) != 5 || e.available(y) != 2 {
		t.Fatalf("残り %d と %d", e.available(x), e.available(y))
	}
	_, err = e.order().ConfirmReservation(ctx, connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: uuid.NewV7().String()}))
	wantCode(t, "ない引当", err, connect.CodeNotFound)
}

func TestExpiry(t *testing.T) {
	e := start(t)
	x := e.sku("a", 5)
	kept, err := e.reserve("kept", line("a", x, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.order().ConfirmReservation(t.Context(), connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: kept.GetReservation().GetId()})); err != nil {
		t.Fatal(err)
	}
	left, err := e.reserve("left", line("a", x, 3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.DB.Exec(t.Context(), `UPDATE reservations SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, "期限切れの分だけ戻る", func() bool { return e.available(x) == 4 })
	_, err = e.order().ConfirmReservation(t.Context(), connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: left.GetReservation().GetId()}))
	wantCode(t, "期限切れの確定", err, connect.CodeFailedPrecondition)
}

func TestAccess(t *testing.T) {
	e := start(t)
	ctx, x := t.Context(), e.sku("a", 5)
	receive := func(c inventoryv1connect.InventoryServiceClient, shop string) error {
		_, err := c.ReceiveStock(ctx, connect.NewRequest(&inventoryv1.ReceiveStockRequest{ShopId: shop, SkuId: x, Quantity: 1, IdempotencyKey: "z"}))
		return err
	}
	wantCode(t, "他店舗を名乗る入荷", receive(e.seller("b"), "a"), connect.CodePermissionDenied)
	wantCode(t, "他店舗のSKUへの入荷", receive(e.seller("b"), "b"), connect.CodeNotFound)
	_, err := e.seller("b").ListStocks(ctx, connect.NewRequest(&inventoryv1.ListStocksRequest{ShopId: "a"}))
	wantCode(t, "他店舗の在庫一覧", err, connect.CodePermissionDenied)
	res, err := e.seller("b").ListStockMovements(ctx, connect.NewRequest(&inventoryv1.ListStockMovementsRequest{ShopId: "b", SkuId: x}))
	if err != nil || len(res.Msg.GetMovements()) != 0 {
		t.Fatalf("他店舗の履歴が見えます: %v %v", res, err)
	}
	_, err = e.seller("a").ReserveStock(ctx, connect.NewRequest(&inventoryv1.ReserveStockRequest{OrderId: "o", IdempotencyKey: "k", Lines: []*inventoryv1.ReserveLine{line("a", x, 1)}}))
	wantCode(t, "出店者による引当", err, connect.CodePermissionDenied)
}

func TestProductChangesKeepStock(t *testing.T) {
	e := start(t)
	x := e.sku("a", 5)
	name := func() string {
		res, err := e.seller("a").ListStocks(t.Context(), connect.NewRequest(&inventoryv1.ListStocksRequest{ShopId: "a"}))
		if err != nil || len(res.Msg.GetStocks()) != 1 || res.Msg.GetStocks()[0].GetOnHand() != 5 {
			t.Fatalf("got %v %v", res, err)
		}
		return res.Msg.GetStocks()[0].GetName()
	}
	e.productChanged("a", x, "新しい名前", 3)
	testkit.Eventually(t, "名前の反映", func() bool { return name() == "新しい名前 白" })
	e.productChanged("a", x, "古い名前", 2) // 遅れて届いた
	testkit.Eventually(t, "古いイベントの処理", func() bool { return e.count(`SELECT count(*) FROM kit.inbox`) == 3 })
	if name() != "新しい名前 白" {
		t.Fatal("古いイベントで名前が戻りました")
	}
}

// 店舗別注文の取消では、その店舗の分だけが戻る。同じ知らせが2回来ても1回だけ戻す。
func TestCanceledSellerOrderReturnsStock(t *testing.T) {
	e := start(t)
	ctx, x, y := t.Context(), e.sku("a", 5), e.sku("b", 5)
	r, err := e.reserve("r", line("a", x, 2), line("b", y, 2))
	if err != nil {
		t.Fatal(err)
	}
	id := r.GetReservation().GetId()
	if _, err := e.order().ConfirmReservation(ctx, connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: id})); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := postgres.InTx(ctx, e.app.DB, func(tx pgx.Tx) error {
			return event.NewOutbox("order").Add(ctx, tx, "a", time.Now(), &orderv1.SellerOrderCanceled{ReservationId: id})
		}); err != nil {
			t.Fatal(err)
		}
	}
	testkit.Eventually(t, "取消の処理", func() bool { return e.count(`SELECT count(*) FROM kit.inbox`) == 4 }) // 商品2件と取消2件
	if got := e.available(x); got != 5 {
		t.Fatalf("戻しすぎです: %d", got)
	}
	if got := e.available(y); got != 3 {
		t.Fatalf("他の店舗の引当が変わりました: %d", got)
	}
}

// 発送した店舗の分だけが在庫から減り、返品では販売できる数だけが戻る。同じ発送の知らせが2回来ても1回だけ減らす。
func TestShipAndReturn(t *testing.T) {
	e := start(t)
	ctx, x, y := t.Context(), e.sku("a", 5), e.sku("b", 5)
	r, err := e.reserve("r", line("a", x, 2), line("b", y, 2))
	if err != nil {
		t.Fatal(err)
	}
	id := r.GetReservation().GetId()
	if _, err := e.order().ConfirmReservation(ctx, connect.NewRequest(&inventoryv1.ConfirmReservationRequest{ReservationId: id})); err != nil {
		t.Fatal(err)
	}
	publish := func(m proto.Message) {
		if err := postgres.InTx(ctx, e.app.DB, func(tx pgx.Tx) error {
			return event.NewOutbox("fulfillment").Add(ctx, tx, "a", time.Now(), m)
		}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(what, sku string, onHand, reserved int) {
		t.Helper()
		if h, r := e.count(`SELECT on_hand FROM stocks WHERE sku_id = '`+sku+`'`), e.count(`SELECT reserved FROM stocks WHERE sku_id = '`+sku+`'`); h != onHand || r != reserved {
			t.Fatalf("%s: 実際の数 %d、引当 %d", what, h, r)
		}
	}
	for range 2 {
		publish(&fulfillmentv1.ShipmentShipped{ReservationId: id})
	}
	testkit.Eventually(t, "発送の処理", func() bool { return e.count(`SELECT count(*) FROM kit.inbox`) == 4 }) // 商品2件と発送2件
	want("発送した店舗", x, 3, 0)
	want("ほかの店舗", y, 5, 2)

	// すべてを戻そうとしても、発送した分は戻らない。
	if _, err := e.order().ReleaseReservation(ctx, connect.NewRequest(&inventoryv1.ReleaseReservationRequest{ReservationId: id})); err != nil {
		t.Fatal(err)
	}
	want("発送した店舗", x, 3, 0)
	want("ほかの店舗", y, 5, 0)

	publish(&fulfillmentv1.ReturnInspected{OrderId: "o", Lines: []*fulfillmentv1.InspectedLine{{SkuId: x, AcceptedQuantity: 2, RestockQuantity: 1}, {SkuId: y, AcceptedQuantity: 1}}})
	testkit.Eventually(t, "返品の処理", func() bool { return e.count(`SELECT count(*) FROM kit.inbox`) == 5 })
	want("返品", x, 4, 0)
	want("販売できない返品", y, 5, 0)
}
