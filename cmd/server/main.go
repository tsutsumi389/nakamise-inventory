// server は inventory を起動する。
package main

import (
	"net/http"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/inventory/v1/inventoryv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	kitevent "github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-inventory/db"
	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/event"
	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/postgres"
	"github.com/tsutsumi389/nakamise-inventory/internal/adapter/rpc"
	"github.com/tsutsumi389/nakamise-inventory/internal/usecase"
)

func main() {
	app.Main("inventory", db.Migrations(), setup)
}

// setup はAPI、イベントの処理、定期処理を組み立てる。
func setup(a *app.App) error {
	store := postgres.NewStore(a.DB, kitevent.NewOutbox(a.Name))
	h := &rpc.Handler{
		Adjust:  usecase.Adjust{Store: store},
		List:    usecase.List{Store: store},
		Reserve: usecase.Reserve{Store: store},
		Confirm: usecase.Confirm{Store: store},
		Release: usecase.Release{Store: store},
	}
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return inventoryv1connect.NewInventoryServiceHandler(h, opts...)
	})
	sub := kitevent.NewSubscriber(a.Name, a.DB, a.JS, a.Log)
	event.Subscribe(sub, store)
	a.Go(sub.Run)
	a.Go(usecase.Expire{Store: store, Log: a.Log}.Run)
	return nil
}
