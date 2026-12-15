// Command ghostduck is an anonymous, text-only chat with a random stranger,
// in your terminal.
//
//	ghostduck serve [-addr :7777]          run the relay
//	ghostduck [-server ws://host:7777/ws]  chat
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/drfarr/ghost-duck/internal/server"
	"github.com/drfarr/ghost-duck/internal/tui"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		addr := fs.String("addr", envOr("GHOSTDUCK_ADDR", ":7777"), "address to listen on")
		_ = fs.Parse(os.Args[2:])

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := server.ListenAndServe(ctx, *addr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	fs := flag.NewFlagSet("ghostduck", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `ghostduck: anonymous text chat with a random stranger.

Usage:
  ghostduck [-server URL]   start chatting
  ghostduck serve [-addr]   run the relay server

Flags:
`)
		fs.PrintDefaults()
	}
	srv := fs.String("server", envOr("GHOSTDUCK_SERVER", "ws://localhost:7777/ws"), "relay WebSocket URL")
	_ = fs.Parse(os.Args[1:])

	if err := tui.Run(*srv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
