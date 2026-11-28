// zadig-lite：一个功能与 Zadig（环境 + 流水线）保持一致的轻量实现。
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cfg := server.ConfigFromEnv()
	s, err := server.New(ctx, cfg)
	if err != nil {
		log.Fatalf("start: %v", err)
	}
	srv := &http.Server{Addr: cfg.Addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}()
	log.Printf("zadig-lite listening on %s (job namespace %q, object storage %q)", cfg.Addr, cfg.JobNamespace, cfg.S3.Endpoint)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	os.Exit(0)
}
