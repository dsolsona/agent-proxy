package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"agent-proxy/internal/managed"
)

func manage(args []string) error {
	if args[0] == "_daemon" {
		return managed.Daemon()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if args[0] == "init" {
		f := flag.NewFlagSet("init", flag.ContinueOnError)
		path := f.String("config", "config.yaml", "operator policy")
		ring := f.Bool("keyring", false, "store generated daemon secrets in Secret Service")
		key := f.String("client-key", "", "private key matching explicit kube client pin")
		if f.Parse(args[1:]) != nil || f.NArg() != 0 {
			return errors.New("invalid init arguments")
		}
		if err := managed.Init(ctx, *path, *ring, *key); err != nil {
			return err
		}
		fmt.Println("initialized")
		return nil
	}
	if len(args) != 1 {
		return errors.New("unexpected arguments")
	}
	switch args[0] {
	case "start":
		if err := managed.Start(ctx); err != nil {
			return err
		}
	case "stop":
		if err := managed.Control(true); err != nil {
			return err
		}
		fmt.Println("stopped")
		return nil
	case "status":
		if err := managed.Control(false); err != nil {
			return err
		}
	}
	fmt.Println("running")
	return nil
}
