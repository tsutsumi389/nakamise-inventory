-- +goose Up
-- 発送した明細。引当は終わっているが、在庫には戻らない。
ALTER TABLE reservation_lines ADD COLUMN shipped boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT reservation_lines_one_end CHECK (NOT (released AND shipped));
ALTER TABLE stock_movements DROP CONSTRAINT stock_movements_kind_check,
    ADD CONSTRAINT stock_movements_kind_check CHECK (kind IN ('received', 'counted', 'reserved', 'released', 'expired', 'shipped', 'returned'));

-- +goose Down
ALTER TABLE stock_movements DROP CONSTRAINT stock_movements_kind_check,
    ADD CONSTRAINT stock_movements_kind_check CHECK (kind IN ('received', 'counted', 'reserved', 'released', 'expired'));
ALTER TABLE reservation_lines DROP COLUMN shipped;
