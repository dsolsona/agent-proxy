package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"agent-proxy/internal/cloud"
	"agent-proxy/internal/config"
	"agent-proxy/internal/database"
	"agent-proxy/internal/githubapp"
	"agent-proxy/internal/kube"
	"agent-proxy/internal/mcp"
	"agent-proxy/internal/proxy"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(os.Args[1:], logger); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, logger *slog.Logger) error {
	if len(args) == 0 || args[0] != "check" && args[0] != "serve" && args[0] != "kubeconfig" {
		return errors.New("usage: agent-proxy {check|serve|kubeconfig} -config FILE")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	path := flags.String("config", "config.yaml", "gateway YAML file")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	file, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer file.Close()
	cfg, err := config.Read(file)
	if err != nil {
		return err
	}
	if args[0] == "check" {
		fmt.Println("configuration valid")
		return nil
	}
	if args[0] == "kubeconfig" {
		return kube.Write(os.Stdout, cfg)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server := http.Server{
		Addr: cfg.Listen.String(), Handler: proxy.New(cfg, logger),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0),
	}
	if cfg.GitHub != nil {
		server.Handler, err = githubapp.New(ctx, cfg, logger)
		if err != nil {
			return err
		}
	}
	if cfg.MCP != nil {
		server.Handler, err = mcp.New(ctx, cfg, logger)
		if err != nil {
			return err
		}
	}
	if cfg.Cloud != nil {
		server.Handler, err = cloud.New(ctx, *cfg.Cloud, logger)
		if err != nil {
			return err
		}
	}
	if cfg.Kube != nil {
		server.TLSConfig, err = kube.ListenerTLS(ctx, *cfg.Kube)
		if err != nil {
			return err
		}
		server.Handler, err = kube.New(cfg, logger)
		if err != nil {
			return err
		}
	}
	if cfg.Postgres != nil {
		manager, err := database.New(ctx, cfg, logger)
		if err != nil {
			return err
		}
		defer manager.Close()
		server.Handler = manager

	}
	go func() { <-ctx.Done(); server.Close() }()
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, e := netip.ParseAddrPort(r.RemoteAddr)
		if e != nil || peer.Addr() != cfg.Peer {
			logger.Warn("deny", "reason", "peer")
			w.WriteHeader(403)
			return
		}
		handler.ServeHTTP(w, r)
	})
	logger.Info("starting", "worker", cfg.Worker, "listen", server.Addr)
	if cfg.Kube != nil {
		err = server.ListenAndServeTLS("", "")
	} else {
		err = server.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
