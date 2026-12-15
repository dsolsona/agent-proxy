package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"agent-proxy/internal/config"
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
	if len(args) == 0 || args[0] != "check" && args[0] != "serve" {
		return errors.New("usage: agent-proxy {check|serve} -config FILE")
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
	server := http.Server{
		Addr: cfg.Listen.String(), Handler: proxy.New(cfg, logger),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0),
	}
	logger.Info("starting", "worker", cfg.Worker, "listen", server.Addr)
	return server.ListenAndServe()
}
