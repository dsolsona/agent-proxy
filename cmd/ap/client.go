package main

import (
	"bytes"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"agent-proxy/internal/config"
	"agent-proxy/internal/kube"
)

var unavailable = errors.New("client settings unavailable")

func clientDir() string {
	if dir := os.Getenv("AP_CLIENT_DIR"); dir != "" {
		if !filepath.IsAbs(dir) {
			return ""
		}
		return dir
	}
	root, err := config.StateDir()
	if err != nil {
		return ""
	}
	return root + "/client"
}

// Provisioning installs a private directory. Do not follow links to
// unrelated credentials or accept writable trust material.
func clientFiles(dir string, names ...string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return false
	}
	for _, name := range names {
		info, err = os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 65536 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			return false
		}
		mask := os.FileMode(0077)
		if strings.HasSuffix(name, ".pem") {
			mask = 0022
		}
		if info.Mode().Perm()&mask != 0 {
			return false
		}
	}
	return true
}

func provision(tool string) error {
	mode := "postgres"
	switch tool {
	case "git", "gh":
		mode = "github"
	case "gcloud":
		mode = "cloud"
	}
	if mode == "postgres" {
		if os.Getenv("AP_CONTROL") != "" || os.Getenv("AP_TOKEN") != "" {
			return nil
		}
	} else {
		for _, k := range []string{"AP_PROXY", "AP_CA", "AP_CONFIG", "AP_CLOUD_PASSWORD"} {
			if os.Getenv(k) != "" {
				return nil
			}
		}
	}
	dir := clientDir()
	files := []string{mode + ".addr"}
	if mode == "postgres" {
		files = append(files, "postgres.control")
		if tool == "psql" {
			files = append(files, "postgres.password")
		}
	} else {
		files = append(files, mode+".pem", mode+".password")
	}
	if !clientFiles(dir, files...) {
		return unavailable
	}
	addr, err := os.ReadFile(dir + "/" + mode + ".addr")
	if err != nil {
		return unavailable
	}
	isolate()
	if mode == "postgres" {
		os.Setenv("AP_CONTROL", string(addr))
		os.Setenv("AP_TOKEN", dir+"/postgres.control")
		os.Setenv("AP_DB_PASSWORD", dir+"/postgres.password")
	} else {
		os.Setenv("AP_PROXY", "http://"+string(addr))
		os.Setenv("AP_CA", dir+"/"+mode+".pem")
		cache, e := os.UserCacheDir()
		if e != nil || !filepath.IsAbs(cache) {
			return unavailable
		}
		sdk := filepath.Join(cache, "agent-proxy", mode)
		if os.MkdirAll(sdk, 0700) != nil {
			return unavailable
		}
		os.Setenv("AP_CONFIG", sdk)
		os.Setenv("AP_CLOUD_PASSWORD", dir+"/"+mode+".password")
	}
	return nil
}

func kubectl(args []string) error {
	dir := clientDir()
	if dir == "" || len(args) < 2 || !config.Name(args[0]) {
		return errors.New("usage: ap kubectl CONTEXT COMMAND ...")
	}
	if !clientFiles(dir, "kube.context") || !clientFiles(dir+"/kube", "config", args[0]+".pem", args[0]+".key", args[0]+"-gateway.pem") {
		return unavailable
	}
	name, e := os.ReadFile(dir + "/kube.context")
	if e != nil || string(name) != args[0] || !assignedKubeconfig(dir, args[0]) {
		return unavailable
	}
	for _, arg := range args[1:] {
		flag, _, _ := strings.Cut(arg, "=")
		// kubectl normalizes underscores. A preceding option can consume a
		// literal "--" as its value, so it cannot safely end this check.
		switch strings.ReplaceAll(flag, "_", "-") {
		case "--username", "--password", "--cache-dir", "--kubeconfig", "--context", "--cluster", "--user", "--server", "--token", "--certificate-authority", "--client-certificate", "--client-key", "--insecure-skip-tls-verify", "--tls-server-name", "--proxy-url":
			return errors.New("conflicting kubectl settings")
		}
		// pflag expands boolean shorthands before a value-taking -s
		// (for example -AsURL). Keep common attached namespace/output
		// values, and require a separate value for ambiguous short forms.
		if short, ok := strings.CutPrefix(flag, "-"); ok && !strings.HasPrefix(short, "-") &&
			!strings.HasPrefix(short, "n") && !strings.HasPrefix(short, "o") && strings.Contains(short, "s") {
			return errors.New("conflicting kubectl server")
		}
	}
	path, e := exec.LookPath("kubectl")
	if e != nil {
		return errors.New("kubectl unavailable")
	}
	isolate()
	os.Setenv("KUBECONFIG", dir+"/kube/config")
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return unavailable
	}
	argv := []string{"kubectl", "--kubeconfig=" + dir + "/kube/config", "--context=" + args[0], "--cache-dir=" + cache + "/agent-proxy/kube"}
	return syscall.Exec(path, append(argv, args[1:]...), os.Environ())
}

// Compare the entire credential-free template before invoking kubectl.
// This also rejects extra contexts, exec plugins and alternate transports.
func assignedKubeconfig(dir, name string) bool {
	data, err := os.ReadFile(dir + "/kube/config")
	if err != nil {
		return false
	}
	_, rest, ok := strings.Cut(string(data), "    server: https://")
	if !ok {
		return false
	}
	server, _, _ := strings.Cut(rest, "\n")
	addr, err := netip.ParseAddrPort(server)
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		return false
	}
	var expected bytes.Buffer
	c := config.Config{Listen: addr, Kube: &config.Kube{Context: name}}
	return kube.Write(&expected, c) == nil && bytes.Equal(data, expected.Bytes())
}

func psql(args []string) (int, error) {
	if len(args) == 0 || !config.Name(args[0]) || !psqlOptions(args[1:]) {
		return 2, errors.New("usage: ap psql NAME [options]")
	}
	path, e := exec.LookPath("psql")
	if e != nil {
		return 1, errors.New("psql unavailable")
	}
	raw, e := os.ReadFile(os.Getenv("AP_DB_PASSWORD"))
	password := strings.TrimSpace(string(raw))
	if e != nil || len(password) < 32 || strings.ContainsAny(password, "\x00\r\n") {
		return 1, unavailable
	}
	res, e := request([]string{"lease", args[0]})
	if e != nil {
		return 1, e
	}
	defer res.Body.Close()
	db, user, port := res.Header.Get("Ap-Database"), res.Header.Get("Ap-User"), res.Header.Get("Ap-Port")
	n, e := strconv.ParseUint(port, 10, 16)
	if e != nil || n == 0 || !config.Name(user) || !config.Name(db) {
		return 1, unavailable
	}
	// Scope the password to the assigned local endpoint even for reconnects.
	f, e := os.CreateTemp("", "ap-pgpass-*")
	if e != nil {
		return 1, unavailable
	}
	defer f.Close()
	if os.Remove(f.Name()) != nil {
		return 1, unavailable
	}
	escaped := strings.NewReplacer(`\`, `\\`, ":", `\:`).Replace(password)
	_, e = f.WriteString("127.0.0.1:" + port + ":" + db + ":" + user + ":" + escaped + "\n")
	if e != nil {
		return 1, unavailable
	}
	cmd := exec.Command(path, append([]string{"-X", "-w"}, args[1:]...)...)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "PG") && !strings.HasPrefix(entry, "AP_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "PGHOST=127.0.0.1", "PGPORT="+port, "PGDATABASE="+db, "PGUSER="+user, "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/proc/self/fd/3")
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(signals)
	if e = cmd.Start(); e != nil {
		return 1, errors.New("psql failed to start")
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-signals:
				cmd.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()
	if err := cmd.Wait(); err != nil {
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return cmd.ProcessState.ExitCode(), nil
	}
	return 0, nil
}

// A provisioned client must not forward an operator's provider environment
// to stock tools or to their subprocesses.
func isolate() {
	for _, entry := range os.Environ() {
		k, _, _ := strings.Cut(entry, "=")
		switch k {
		case "HOME", "USER", "LOGNAME", "PATH", "TMPDIR", "TERM", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "COLORTERM", "NO_COLOR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL":
			continue
		}
		os.Unsetenv(k)
	}
}

// Accept psql display and input options. A positional database or a
// connection option can replace the assigned endpoint or its credentials.
func psqlOptions(args []string) bool {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if strings.HasPrefix(arg, "--") {
			key, _, attached := strings.Cut(arg, "=")
			switch key {
			case "--command", "--file", "--set", "--variable", "--pset", "--field-separator", "--record-separator", "--output", "--table-attr", "--title":
				if !attached {
					if len(args) == 0 {
						return false
					}
					args = args[1:]
				}
			case "--csv", "--no-align", "--tuples-only", "--quiet", "--no-psqlrc", "--no-password", "--single-transaction", "--expanded", "--echo-all", "--echo-queries", "--html", "--list", "--help", "--version":
				if attached {
					return false
				}
			default:
				return false
			}
			continue
		}
		if len(arg) < 2 || arg[0] != '-' {
			return false
		}
		for i := 1; i < len(arg); i++ {
			if strings.ContainsRune("cfvPFRoCT", rune(arg[i])) {
				if i == len(arg)-1 {
					if len(args) == 0 {
						return false
					}
					args = args[1:]
				}
				break
			}
			if !strings.ContainsRune("aAbEeHlnqstVwxXz0?1", rune(arg[i])) {
				return false
			}
		}
	}
	return true
}
