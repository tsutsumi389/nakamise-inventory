// Package rpc は、APIの要求と返答を業務の言葉に置き換える。
package rpc

import (
	"context"
	"errors"
	"time"
	"uuid"

	"connectrpc.com/connect"
	inventoryv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-inventory/internal/domain"
	"github.com/tsutsumi389/nakamise-inventory/internal/usecase"
)

const (
	defaultPageSize = 50
	maxPageSize     = 100
	maxBatch        = 100
)

// Handler は InventoryService の実装。
type Handler struct {
	Adjust  usecase.Adjust
	List    usecase.List
	Reserve usecase.Reserve
	Confirm usecase.Confirm
	Release usecase.Release
}

func (h *Handler) ReceiveStock(ctx context.Context, req *connect.Request[inventoryv1.ReceiveStockRequest]) (*connect.Response[inventoryv1.ReceiveStockResponse], error) {
	m := req.Msg
	if err := requireIDs(m.GetSkuId()); err != nil {
		return nil, err
	}
	s, err := h.Adjust.Receive(ctx, usecase.AdjustInput{ShopID: m.GetShopId(), SKUID: m.GetSkuId(), Quantity: m.GetQuantity(), Note: m.GetNote(), Key: m.GetIdempotencyKey()})
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&inventoryv1.ReceiveStockResponse{Stock: toStock(s)}), nil
}

func (h *Handler) CountStock(ctx context.Context, req *connect.Request[inventoryv1.CountStockRequest]) (*connect.Response[inventoryv1.CountStockResponse], error) {
	m := req.Msg
	if err := requireIDs(m.GetSkuId()); err != nil {
		return nil, err
	}
	s, err := h.Adjust.Count(ctx, usecase.AdjustInput{ShopID: m.GetShopId(), SKUID: m.GetSkuId(), Quantity: m.GetCounted(), Note: m.GetNote(), Key: m.GetIdempotencyKey()})
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&inventoryv1.CountStockResponse{Stock: toStock(s)}), nil
}

func (h *Handler) ListStocks(ctx context.Context, req *connect.Request[inventoryv1.ListStocksRequest]) (*connect.Response[inventoryv1.ListStocksResponse], error) {
	after, size, err := page(req.Msg.GetPageToken(), req.Msg.GetPageSize(), uuid.Nil().String())
	if err != nil {
		return nil, err
	}
	rows, err := h.List.Stocks(ctx, req.Msg.GetShopId(), after, size+1)
	if err != nil {
		return nil, toError(err)
	}
	res := &inventoryv1.ListStocksResponse{}
	if len(rows) > int(size) {
		rows = rows[:size]
		res.NextPageToken = rows[size-1].SKUID
	}
	for i := range rows {
		res.Stocks = append(res.Stocks, toStock(&rows[i]))
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) ListStockMovements(ctx context.Context, req *connect.Request[inventoryv1.ListStockMovementsRequest]) (*connect.Response[inventoryv1.ListStockMovementsResponse], error) {
	if err := requireIDs(req.Msg.GetSkuId()); err != nil {
		return nil, err
	}
	before, size, err := page(req.Msg.GetPageToken(), req.Msg.GetPageSize(), uuid.Max().String())
	if err != nil {
		return nil, err
	}
	rows, err := h.List.Movements(ctx, req.Msg.GetShopId(), req.Msg.GetSkuId(), before, size+1)
	if err != nil {
		return nil, toError(err)
	}
	res := &inventoryv1.ListStockMovementsResponse{}
	if len(rows) > int(size) {
		rows = rows[:size]
		res.NextPageToken = rows[size-1].ID
	}
	for _, m := range rows {
		res.Movements = append(res.Movements, &inventoryv1.StockMovement{
			SkuId: m.SKUID, Kind: movementKinds[m.Kind], OnHandDelta: m.OnHandDelta, ReservedDelta: m.ReservedDelta,
			Reference: m.Reference, Note: m.Note, OccurredAt: timestamppb.New(m.OccurredAt),
		})
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) BatchGetAvailability(ctx context.Context, req *connect.Request[inventoryv1.BatchGetAvailabilityRequest]) (*connect.Response[inventoryv1.BatchGetAvailabilityResponse], error) {
	ids := req.Msg.GetSkuIds()
	if len(ids) > maxBatch {
		return nil, invalid("一度に指定できるSKUは100件までです")
	}
	if err := requireIDs(ids...); err != nil {
		return nil, err
	}
	got, err := h.List.Availability(ctx, ids)
	if err != nil {
		return nil, toError(err)
	}
	res := &inventoryv1.BatchGetAvailabilityResponse{}
	for _, id := range ids {
		if n, ok := got[id]; ok {
			res.Availabilities = append(res.Availabilities, &inventoryv1.Availability{SkuId: id, Available: n})
		}
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) ReserveStock(ctx context.Context, req *connect.Request[inventoryv1.ReserveStockRequest]) (*connect.Response[inventoryv1.ReserveStockResponse], error) {
	m := req.Msg
	in := usecase.ReserveInput{OrderID: m.GetOrderId(), TTL: time.Duration(m.GetTtlSeconds()) * time.Second, Key: m.GetIdempotencyKey()}
	for _, l := range m.GetLines() {
		if err := requireIDs(l.GetSkuId()); err != nil {
			return nil, err
		}
		in.Lines = append(in.Lines, domain.Line{ShopID: l.GetShopId(), SKUID: l.GetSkuId(), Quantity: l.GetQuantity()})
	}
	r, shortages, err := h.Reserve.Do(ctx, in)
	if err != nil {
		return nil, toError(err)
	}
	res := &inventoryv1.ReserveStockResponse{}
	if r != nil {
		res.Reservation = toReservation(r)
	}
	for _, s := range shortages {
		res.Shortages = append(res.Shortages, &inventoryv1.Shortage{SkuId: s.SKUID, Requested: s.Requested, Available: s.Available})
	}
	return connect.NewResponse(res), nil
}

func (h *Handler) ConfirmReservation(ctx context.Context, req *connect.Request[inventoryv1.ConfirmReservationRequest]) (*connect.Response[inventoryv1.ConfirmReservationResponse], error) {
	if err := requireIDs(req.Msg.GetReservationId()); err != nil {
		return nil, err
	}
	r, err := h.Confirm.Do(ctx, req.Msg.GetReservationId())
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&inventoryv1.ConfirmReservationResponse{Reservation: toReservation(r)}), nil
}

func (h *Handler) ReleaseReservation(ctx context.Context, req *connect.Request[inventoryv1.ReleaseReservationRequest]) (*connect.Response[inventoryv1.ReleaseReservationResponse], error) {
	if err := requireIDs(req.Msg.GetReservationId()); err != nil {
		return nil, err
	}
	r, err := h.Release.Do(ctx, req.Msg.GetReservationId(), req.Msg.GetShopId())
	if err != nil {
		return nil, toError(err)
	}
	return connect.NewResponse(&inventoryv1.ReleaseReservationResponse{Reservation: toReservation(r)}), nil
}

func invalid(msg string) error { return connect.NewError(connect.CodeInvalidArgument, errors.New(msg)) }

func requireIDs(ids ...string) error {
	for _, id := range ids {
		// DBが返す形と比べられるよう、小文字とハイフンの形だけを受ける。
		if u, err := uuid.Parse(id); err != nil || u.String() != id {
			return invalid("IDの形式が正しくありません")
		}
	}
	return nil
}

func page(token string, size int32, first string) (string, int32, error) {
	if token == "" {
		token = first
	} else if err := requireIDs(token); err != nil {
		return "", 0, err
	}
	if size <= 0 {
		size = defaultPageSize
	}
	return token, min(size, maxPageSize), nil
}

// toError は業務のエラーをAPIのエラーに変える。それ以外はそのまま返し、server が中身を隠す。
func toError(err error) error {
	for code, targets := range map[connect.Code][]error{
		connect.CodeInvalidArgument: {
			domain.ErrInvalidQuantity, domain.ErrInvalidCount, domain.ErrInvalidOrder, domain.ErrInvalidLines, domain.ErrInvalidTTL,
			usecase.ErrInvalidKey, usecase.ErrInvalidNote,
		},
		connect.CodeFailedPrecondition: {domain.ErrCountBelowHeld, domain.ErrTooMany, domain.ErrReservationEnded},
		connect.CodeAlreadyExists:      {domain.ErrKeyReused},
		connect.CodeNotFound:           {domain.ErrStockNotFound, domain.ErrReservationNotFound},
	} {
		for _, target := range targets {
			if errors.Is(err, target) {
				return connect.NewError(code, target)
			}
		}
	}
	return err
}

var movementKinds = map[domain.MovementKind]inventoryv1.MovementKind{
	domain.Received: inventoryv1.MovementKind_MOVEMENT_KIND_RECEIVED,
	domain.Counted:  inventoryv1.MovementKind_MOVEMENT_KIND_COUNTED,
	domain.Reserved: inventoryv1.MovementKind_MOVEMENT_KIND_RESERVED,
	domain.Released: inventoryv1.MovementKind_MOVEMENT_KIND_RELEASED,
	domain.Expired:  inventoryv1.MovementKind_MOVEMENT_KIND_EXPIRED,
	domain.Shipped:  inventoryv1.MovementKind_MOVEMENT_KIND_SHIPPED,
	domain.Returned: inventoryv1.MovementKind_MOVEMENT_KIND_RETURNED,
}

var statuses = map[domain.Status]inventoryv1.ReservationStatus{
	domain.StatusHeld:      inventoryv1.ReservationStatus_RESERVATION_STATUS_HELD,
	domain.StatusConfirmed: inventoryv1.ReservationStatus_RESERVATION_STATUS_CONFIRMED,
	domain.StatusReleased:  inventoryv1.ReservationStatus_RESERVATION_STATUS_RELEASED,
	domain.StatusExpired:   inventoryv1.ReservationStatus_RESERVATION_STATUS_EXPIRED,
}

func toStock(s *domain.Stock) *inventoryv1.Stock {
	return &inventoryv1.Stock{
		SkuId: s.SKUID, ShopId: s.ShopID, SkuCode: s.Code, Name: s.Name,
		OnHand: s.OnHand, Reserved: s.Reserved, Available: s.Available(),
	}
}

func toReservation(r *domain.Reservation) *inventoryv1.StockReservation {
	res := &inventoryv1.StockReservation{Id: r.ID, OrderId: r.OrderID, Status: statuses[r.Status], ExpiresAt: timestamppb.New(r.ExpiresAt)}
	for _, l := range r.Lines {
		res.Lines = append(res.Lines, &inventoryv1.ReservationLine{ShopId: l.ShopID, SkuId: l.SKUID, Quantity: l.Quantity, Released: l.Released, Shipped: l.Shipped})
	}
	return res
}
