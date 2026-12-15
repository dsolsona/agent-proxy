// Command ap prepares client settings and replaces itself with the stock CLI.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "connect", "connections", "disconnect":
			if err := control(os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	if len(os.Args) < 2 || os.Args[1] != "gcloud" || os.Getenv("AP_CA") == "" || os.Getenv("AP_PROXY") == "" || os.Getenv("AP_CONFIG") == "" {
		fmt.Fprintln(os.Stderr, "usage: AP_CA=... AP_PROXY=... AP_CONFIG=... ap gcloud ...")
		os.Exit(2)
	}
	for key, value := range map[string]string{"CLOUDSDK_CONFIG": os.Getenv("AP_CONFIG"), "CLOUDSDK_AUTH_DISABLE_CREDENTIALS": "true", "CLOUDSDK_CORE_CUSTOM_CA_CERTS_FILE": os.Getenv("AP_CA"), "CLOUDSDK_CORE_DISABLE_USAGE_REPORTING": "true", "CLOUDSDK_COMPONENT_MANAGER_DISABLE_UPDATE_CHECK": "true", "https_proxy": os.Getenv("AP_PROXY"), "HTTPS_PROXY": os.Getenv("AP_PROXY"), "http_proxy": os.Getenv("AP_PROXY"), "HTTP_PROXY": os.Getenv("AP_PROXY"), "no_proxy": "", "NO_PROXY": ""} {
		os.Setenv(key, value)
	}
	path, err := exec.LookPath("gcloud")
	if err == nil {
		err = syscall.Exec(path, os.Args[1:], os.Environ())
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
