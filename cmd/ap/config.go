package main

import (
	"errors"
	"flag"
	"os"

	"agent-proxy/internal/config"
)

func show(args []string) error {
	usage := errors.New("usage: ap config show --effective [-config FILE]")
	if len(args) == 0 || args[0] != "show" {
		return usage
	}
	f := flag.NewFlagSet("show", flag.ContinueOnError)
	path := f.String("config", "config.yaml", "gateway YAML")
	effective := f.Bool("effective", false, "show validated settings")
	if f.Parse(args[1:]) != nil || !*effective || f.NArg() != 0 {
		return usage
	}
	file, err := os.Open(*path)
	if err != nil {
		return errors.New("configuration unavailable")
	}
	defer file.Close()
	modes, err := config.ReadDaemon(file)
	if err != nil {
		return err
	}
	return config.Show(os.Stdout, modes)
}
