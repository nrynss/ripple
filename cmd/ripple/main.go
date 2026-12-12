package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/nrynss/ripple/internal/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := app.NewServer(app.FromEnv(os.Getenv))
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Ripple listening on %s", ln.Addr())
	if err := app.Serve(ctx, srv, ln); err != nil {
		log.Fatal(err)
	}
}
