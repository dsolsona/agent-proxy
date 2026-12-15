package main

import (
	"agent-proxy/internal/config"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"
)

func control(args []string) error {
	addr, err := netip.ParseAddrPort(os.Getenv("AP_CONTROL"))
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		return errors.New("set AP_CONTROL to loopback IPv4:port")
	}
	if len(args) > 2 || len(args) == 2 && (!config.Name(args[1]) || args[0] == "connections") || len(args) == 1 && args[0] == "connect" {
		return errors.New("usage: ap connect NAME | connections | disconnect [NAME]")
	}
	token, err := os.ReadFile(os.Getenv("AP_TOKEN"))
	if err != nil {
		return errors.New("set AP_TOKEN to control token file")
	}
	req, err := http.NewRequest("POST", "http://"+addr.String()+"/"+strings.Join(args, "/"), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	client := http.Client{Transport: &http.Transport{}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("control unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("control request failed: " + res.Status)
	}
	_, err = io.Copy(os.Stdout, res.Body)
	return err
}
