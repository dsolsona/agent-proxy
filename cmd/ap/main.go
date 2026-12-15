// Command ap manages one local daemon and launches provisioned clients.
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

const usage = `Usage:
  ap config show --effective [-config FILE]
  ap init [-config FILE] [--keyring] [--client-key FILE]
  ap start | status | stop
  ap connect NAME | connections | disconnect [NAME]
  ap psql NAME [input and display options]
  ap kubectl CONTEXT COMMAND [args...]
  ap git | gh | gcloud [args...]

The default policy is config.yaml. State lives in the user config directory
under agent-proxy. Provision only client/ to the assigned client. AP_CLIENT_DIR
can select an absolute client directory. See docs/README.md for legacy settings.`

func main() {
	code, err := dispatch(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if code == 0 {
			code = 1
		}
	}
	if code != 0 {
		os.Exit(code)
	}
}

func dispatch(args []string) (int, error) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2, nil
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Println(usage)
		return 0, nil
	case "init", "start", "stop", "status", "_daemon":
		return 0, manage(args)
	case "config":
		return 0, show(args[1:])
	case "kubectl":
		return 0, kubectl(args[1:])
	case "connect", "connections", "disconnect", "psql", "git", "gh", "gcloud":
		if err := provision(args[0]); err != nil {
			return 1, err
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2, nil
	}
	switch args[0] {
	case "psql":
		return psql(args[1:])
	case "connect", "connections", "disconnect":
		return 0, control(args)
	}
	if os.Getenv("AP_CA") == "" || os.Getenv("AP_PROXY") == "" || os.Getenv("AP_CONFIG") == "" {
		return 2, unavailable
	}
	return 0, proxyClient(args)
}

func proxyClient(args []string) error {
	proxy := os.Getenv("AP_PROXY")
	host, ok := strings.CutPrefix(proxy, "http://")
	addr, err := netip.ParseAddrPort(host)
	if !ok || err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		return fmt.Errorf("AP_PROXY must be http://127.0.0.1:PORT")
	}
	password, err := intercept.ClientPassword(os.Getenv("AP_CLOUD_PASSWORD"))
	if err != nil {
		return err
	}
	if args[0] == "gcloud" {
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
	if args[0] != "gcloud" {
		settings = githubSettings(host, password)
	}
	for key, value := range settings {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("invalid client environment")
		}
	}
	path, err := exec.LookPath(args[0])
	if err == nil {
		err = syscall.Exec(path, args, os.Environ())
	}
	return err
}
