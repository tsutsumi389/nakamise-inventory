-- +goose Up
CREATE TABLE stocks (
    sku_id           uuid PRIMARY KEY,
    shop_id          text NOT NULL,
    -- 商品の情報の写し。catalog のイベントで更新する
    sku_code         text NOT NULL,
    name             text NOT NULL,
    product_revision bigint NOT NULL,
    on_hand          bigint NOT NULL DEFAULT 0,
    reserved         bigint NOT NULL DEFAULT 0,
    -- イベントに入れる、SKUごとに増える番号
    revision         bigint NOT NULL DEFAULT 0,
    -- 業務ルールの誤りがあっても、売り越しをDBで止める
    CONSTRAINT stocks_not_oversold CHECK (reserved >= 0 AND on_hand >= reserved)
);
CREATE INDEX stocks_shop ON stocks (shop_id, sku_id);

-- 在庫が動いた履歴。追記だけをする。
CREATE TABLE stock_movements (
    id              uuid PRIMARY KEY,
    shop_id         text NOT NULL,
    sku_id          uuid NOT NULL REFERENCES stocks,
    kind            text NOT NULL CHECK (kind IN ('received', 'counted', 'reserved', 'released', 'expired')),
    on_hand_delta   bigint NOT NULL,
    reserved_delta  bigint NOT NULL,
    reference       text NOT NULL,
    note            text NOT NULL,
    -- 入荷と棚卸だけに入る
    idempotency_key text,
    occurred_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (shop_id, idempotency_key)
);
CREATE INDEX stock_movements_sku ON stock_movements (shop_id, sku_id, id DESC);

CREATE TABLE reservations (
    id              uuid PRIMARY KEY,
    order_id        text NOT NULL,
    idempotency_key text NOT NULL UNIQUE,
    status          text NOT NULL CHECK (status IN ('held', 'confirmed', 'released', 'expired')),
    expires_at      timestamptz NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reservations_expiry ON reservations (expires_at) WHERE status = 'held';

CREATE TABLE reservation_lines (
    reservation_id uuid NOT NULL REFERENCES reservations,
    sku_id         uuid NOT NULL REFERENCES stocks,
    shop_id        text NOT NULL,
    quantity       bigint NOT NULL CHECK (quantity > 0),
    released       boolean NOT NULL DEFAULT false,
    PRIMARY KEY (reservation_id, sku_id)
);

-- +goose Down
DROP TABLE reservation_lines, reservations, stock_movements, stocks;
