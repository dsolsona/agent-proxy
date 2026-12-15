package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"agent-proxy/internal/config"
	"agent-proxy/internal/gateway"
	"agent-proxy/internal/kube"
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
	return gateway.Run(ctx, []config.Config{cfg}, logger)
}
