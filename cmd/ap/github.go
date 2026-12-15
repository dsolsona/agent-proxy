package main

import (
	"os"
	"strconv"
	"strings"
)

func githubSettings(addr, password string) map[string]string {
	for _, entry := range os.Environ() {
		k, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(k, "GH_") || strings.HasPrefix(k, "GITHUB_") || strings.HasPrefix(k, "GIT_TRACE") || strings.HasPrefix(k, "GIT_CONFIG_") || strings.HasPrefix(k, "GIT_SSL_") || strings.HasPrefix(k, "GIT_SSH") {
			os.Unsetenv(k)
		}
	}
	for _, k := range []string{"GIT_CONFIG", "GIT_CURL_VERBOSE", "GIT_ASKPASS", "GIT_EXEC_PATH", "SSH_AUTH_SOCK", "SSH_ASKPASS", "ALL_PROXY", "all_proxy", "GODEBUG", "SSLKEYLOGFILE", "CURL_CA_BUNDLE"} {
		os.Unsetenv(k)
	}
	proxy := "http://ap:" + password + "@" + addr
	ca := os.Getenv("AP_CA")
	env := map[string]string{
		"GH_CONFIG_DIR": os.Getenv("AP_CONFIG"), "GH_TOKEN": "placeholder", "GH_PROMPT_DISABLED": "1", "GH_NO_UPDATE_NOTIFIER": "1", "GH_NO_EXTENSION_UPDATE_NOTIFIER": "1",
		"SSL_CERT_FILE": ca, "SSL_CERT_DIR": "/dev/null", "GIT_SSL_CAINFO": ca, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "https",
		"https_proxy": proxy, "HTTPS_PROXY": proxy, "http_proxy": proxy, "HTTP_PROXY": proxy, "no_proxy": "", "NO_PROXY": "",
	}
	options := [][2]string{{"http.proxy", proxy}, {"http.sslVerify", "true"}, {"http.followRedirects", "false"}, {"credential.helper", ""}, {"http.extraHeader", ""}, {"http.version", "HTTP/1.1"}, {"http.proxyAuthMethod", "basic"}}
	env["GIT_CONFIG_COUNT"] = strconv.Itoa(len(options))
	for i, opt := range options {
		env["GIT_CONFIG_KEY_"+strconv.Itoa(i)] = opt[0]
		env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = opt[1]
	}
	return env
}
