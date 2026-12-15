package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

func control(args []string) error {
	if len(args) > 2 || len(args) == 2 && (!config.Name(args[1]) || args[0] == "connections") || len(args) == 1 && args[0] == "connect" {
		return errors.New("usage: ap connect NAME | connections | disconnect [NAME]")
	}
	res, err := request(args)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(os.Stdout, res.Body)
	return err
}

func request(args []string) (*http.Response, error) {
	addr, err := netip.ParseAddrPort(os.Getenv("AP_CONTROL"))
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		return nil, errors.New("set AP_CONTROL to loopback IPv4:port")
	}
	token, err := os.ReadFile(os.Getenv("AP_TOKEN"))
	if err != nil {
		return nil, errors.New("set AP_TOKEN to control token file")
	}
	req, err := http.NewRequest("POST", "http://"+addr.String()+"/"+strings.Join(args, "/"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	client := http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, ResponseHeaderTimeout: 5 * time.Second, DisableKeepAlives: true}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if args[0] == "lease" {
		client.Timeout = 0
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("control unavailable")
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, errors.New("control request failed: " + http.StatusText(res.StatusCode))
	}
	return res, nil
}
