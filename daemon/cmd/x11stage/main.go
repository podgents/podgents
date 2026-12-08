// Command x11stage runs the standalone pure-Go X11 frame streamer and input relay
// inside the isolated Linux virtual desktop container or microVM.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/podgents/podgents/daemon/internal/x11stage"
)

func main() {
	displayName := flag.String("display", envOr("DISPLAY", ":99"), "X11 display name")
	listenAddr := flag.String("listen", "127.0.0.1:17890", "HTTP/WebSocket listen address")
	tokenFile := flag.String("token-file", "", "file containing the bearer token")
	flag.Parse()

	token := strings.TrimSpace(os.Getenv("VDESKTOP_STREAM_TOKEN"))
	if *tokenFile != "" {
		raw, err := os.ReadFile(*tokenFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "x11stage: read token file: %v\n", err)
			os.Exit(1)
		}
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		fmt.Fprintln(os.Stderr, "x11stage: bearer token is required (--token-file or VDESKTOP_STREAM_TOKEN)")
		os.Exit(1)
	}

	disp, err := x11stage.OpenX11Display(*displayName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "x11stage: %v\n", err)
		os.Exit(1)
	}
	defer disp.Close()

	stageSrv := x11stage.NewServer(disp, token)
	defer stageSrv.Close()

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           stageSrv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "x11stage: listen %s: %v\n", *listenAddr, err)
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
