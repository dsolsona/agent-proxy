// Command ap prepares client settings and replaces itself with the stock CLI.
package main

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"agent-proxy/internal/intercept"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "connect", "connections", "disconnect", "psql", "git", "gh", "gcloud":
			if err := provision(os.Args[1]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		switch os.Args[1] {
		case "psql":
			code, err := psql(os.Args[2:])
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			os.Exit(code)
		case "kubectl":
			if err := kubectl(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "init", "start", "stop", "status", "_daemon":
			if err := manage(os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "config":
			if err := show(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "connect", "connections", "disconnect":
			if err := control(os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	if len(os.Args) < 2 || (os.Args[1] != "gcloud" && os.Args[1] != "git" && os.Args[1] != "gh") || os.Getenv("AP_CA") == "" || os.Getenv("AP_PROXY") == "" || os.Getenv("AP_CONFIG") == "" {
		fmt.Fprintln(os.Stderr, "usage: AP_CLOUD_PASSWORD=... AP_CA=... AP_PROXY=... AP_CONFIG=... ap {gcloud|git|gh} ...")
		os.Exit(2)
	}
	proxy := os.Getenv("AP_PROXY")
	host, ok := strings.CutPrefix(proxy, "http://")
	addr, err := netip.ParseAddrPort(host)
	if !ok || err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		fmt.Fprintln(os.Stderr, "AP_PROXY must be http://127.0.0.1:PORT")
		os.Exit(2)
	}
	password, err := intercept.ClientPassword(os.Getenv("AP_CLOUD_PASSWORD"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if os.Args[1] == "gcloud" {
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if strings.HasPrefix(name, "CLOUDSDK_") || strings.HasPrefix(name, "GOOGLE_") || name == "ALL_PROXY" || name == "all_proxy" {
				os.Unsetenv(name)
			}
		}
	}
	settings := map[string]string{
		"CLOUDSDK_CONFIG":                                 os.Getenv("AP_CONFIG"),
		"CLOUDSDK_AUTH_DISABLE_CREDENTIALS":               "true",
		"CLOUDSDK_CORE_CUSTOM_CA_CERTS_FILE":              os.Getenv("AP_CA"),
		"CLOUDSDK_CORE_DISABLE_USAGE_REPORTING":           "true",
		"CLOUDSDK_COMPONENT_MANAGER_DISABLE_UPDATE_CHECK": "true",
		"CLOUDSDK_PROXY_TYPE":                             "http",
		"CLOUDSDK_PROXY_ADDRESS":                          addr.Addr().String(),
		"CLOUDSDK_PROXY_PORT":                             strconv.Itoa(int(addr.Port())),
		"CLOUDSDK_PROXY_USERNAME":                         "ap",
		"CLOUDSDK_PROXY_PASSWORD":                         password,
		"https_proxy":                                     proxy, "HTTPS_PROXY": proxy, "http_proxy": proxy, "HTTP_PROXY": proxy, "no_proxy": "", "NO_PROXY": "",
	}
	if os.Args[1] != "gcloud" {
		settings = githubSettings(host, password)
	}
	for key, value := range settings {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, "invalid client environment")
			os.Exit(2)
		}
	}
	path, err := exec.LookPath(os.Args[1])
	if err == nil {
		err = syscall.Exec(path, os.Args[1:], os.Environ())
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
