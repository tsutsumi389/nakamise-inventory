# nakamise-inventory

店舗ごとの在庫数、入荷、棚卸、注文のための引当を扱います。

- 販売できる数は、実際にある数から、引き当てた数を引いた数です。
- 引当は全明細をまとめて行い、1つでも足りなければ何も引き当てません。
- 引当には期限があり（既定は15分）、過ぎると自動で戻ります。注文が確定すると期限はなくなります。
- 売り越しは、業務ルールとDBの制約の両方で防ぎます。
- SKUは catalog の `ProductChanged` を受けて在庫0で作ります。
- 店舗別注文が取り消されると、order の `SellerOrderCanceled` を受けて、その店舗の引当を戻します。
- 発送すると、fulfillment の `ShipmentShipped` を受けて、引き当てた分を実際の数から減らします。
- 返品は、fulfillment の `ReturnInspected` を受けて、もう一度販売できる数だけを在庫に戻します。
- 在庫が動くと `StockChanged` を出します。

倉庫は1店舗に1つとして扱います。

## 開発

```sh
export TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres
make check     # 形式、静的検査、テスト
make generate  # db/ を変えたあと
```

## 起動に必要な環境変数

`DATABASE_URL`、`NATS_URL`、`AUTH_ISSUER`、`AUTH_JWKS_URL`、`AUTH_AUDIENCE`。`PORT` の既定は 8080 です。
手元での起動は [nakamise-platform](https://github.com/tsutsumi389/nakamise-platform) を使います。

## 決まり

- テーブルへの問い合わせは、必ず `shop_id` で絞ります。
- 店舗のデータを扱う操作は、最初に `authn.RequireShop` を呼びます。
- 他のサービスのDBは読みません。APIかイベントを使います。
- `db/migrations` の適用済みのファイルは変えず、新しい番号で足します。
