-- 店舗が使う問い合わせは、必ず shop_id で絞る。

-- name: UpsertSku :exec
INSERT INTO stocks (sku_id, shop_id, sku_code, name, product_revision) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (sku_id) DO UPDATE SET sku_code = EXCLUDED.sku_code, name = EXCLUDED.name, product_revision = EXCLUDED.product_revision
WHERE stocks.product_revision < EXCLUDED.product_revision;

-- 複数の注文が互いを待ち続けないよう、必ず同じ順番で占有する。
-- name: LockStocks :many
SELECT * FROM stocks WHERE sku_id = ANY(sqlc.arg(sku_ids)::uuid[]) ORDER BY sku_id FOR UPDATE;

-- name: SaveStock :exec
UPDATE stocks SET on_hand = $2, reserved = $3, revision = $4 WHERE sku_id = $1;

-- name: ListStocks :many
SELECT * FROM stocks WHERE shop_id = sqlc.arg(shop_id) AND sku_id > sqlc.arg(after) ORDER BY sku_id LIMIT sqlc.arg(max_rows);

-- name: ListAvailability :many
SELECT sku_id, (on_hand - reserved)::bigint AS available FROM stocks WHERE sku_id = ANY(sqlc.arg(sku_ids)::uuid[]);

-- name: InsertMovement :exec
INSERT INTO stock_movements (id, shop_id, sku_id, kind, on_hand_delta, reserved_delta, reference, note, idempotency_key)
VALUES (sqlc.arg(id), sqlc.arg(shop_id), sqlc.arg(sku_id), sqlc.arg(kind), sqlc.arg(on_hand_delta), sqlc.arg(reserved_delta),
        sqlc.arg(reference), sqlc.arg(note), nullif(sqlc.arg(idempotency_key)::text, ''));

-- name: FindMovement :one
SELECT sku_id, kind FROM stock_movements WHERE shop_id = sqlc.arg(shop_id) AND idempotency_key = sqlc.arg(idempotency_key)::text;

-- name: ListMovements :many
SELECT id, sku_id, kind, on_hand_delta, reserved_delta, reference, note, occurred_at FROM stock_movements
WHERE shop_id = sqlc.arg(shop_id) AND sku_id = sqlc.arg(sku_id) AND id < sqlc.arg(before)
ORDER BY id DESC LIMIT sqlc.arg(max_rows);

-- name: InsertReservation :execrows
INSERT INTO reservations (id, order_id, idempotency_key, status, expires_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (idempotency_key) DO NOTHING;

-- name: InsertReservationLine :exec
INSERT INTO reservation_lines (reservation_id, sku_id, shop_id, quantity) VALUES ($1, $2, $3, $4);

-- name: GetReservationByKey :one
SELECT * FROM reservations WHERE idempotency_key = $1;

-- name: LockReservation :one
SELECT * FROM reservations WHERE id = $1 FOR UPDATE;

-- name: LockExpiredReservation :one
SELECT * FROM reservations WHERE status = 'held' AND expires_at <= $1
ORDER BY expires_at LIMIT 1 FOR UPDATE SKIP LOCKED;

-- name: ListReservationLines :many
SELECT * FROM reservation_lines WHERE reservation_id = $1 ORDER BY sku_id;

-- name: SaveReservation :exec
UPDATE reservations SET status = $2, updated_at = now() WHERE id = $1;

-- name: SaveReservationLine :exec
UPDATE reservation_lines SET released = $3, shipped = $4 WHERE reservation_id = $1 AND sku_id = $2;
