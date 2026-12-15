// Package managed owns private local daemon state and client provisioning.
package managed

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"

	"crypto/x509"
	"encoding/hex"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"agent-proxy/internal/config"
	"agent-proxy/internal/intercept"
	"agent-proxy/internal/kube"
	"agent-proxy/internal/secrets"
)

var invalid = errors.New("invalid or incomplete managed state")

type manifest struct {
	Config, Directory, Prefix, ClientKey string
	Files                                []string
	Digest                               [32]byte
}

func trustedParent(root string) bool {
	info, err := os.Stat(filepath.Dir(root))
	return err == nil && info.IsDir() && info.Mode().Perm()&0022 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid())
}

func private(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid())
}

func privateFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()) && info.Size() > 0
}

func load(root string) (manifest, error) {
	var m manifest
	if !trustedParent(root) || !private(root) || !private(root+"/operator") || !privateFile(root+"/operator/state") {
		return m, invalid
	}
	b, err := os.ReadFile(root + "/operator/state")
	if err != nil || json.Unmarshal(b, &m) != nil || !filepath.IsAbs(m.Directory) || !filepath.IsAbs(m.Config) {
		return m, invalid
	}
	if len(m.Files) == 0 {
		return m, invalid
	}
	for _, name := range m.Files {
		if !filepath.IsLocal(name) || strings.HasPrefix(name, "operator/") && !privateFile(root+"/"+name) {
			return m, invalid
		}
	}
	return m, nil
}

func random() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func Init(ctx context.Context, path string, ring bool, clientKey string) error {
	root, err := config.StateDir()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return invalid
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return invalid
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return errors.New("configuration unavailable")
	}
	if clientKey != "" {
		clientKey, err = filepath.Abs(clientKey)
		if err != nil {
			return invalid
		}
	}
	m := manifest{Config: path, ClientKey: clientKey, Directory: cwd, Digest: sha256.Sum256(b)}
	if _, err = os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		old, err := load(root)
		if err != nil || !private(root+"/client") || ring != (old.Prefix != "") {
			return invalid
		}
		for _, name := range old.Files {
			file := root + "/" + name
			if !private(filepath.Dir(file)) || !privateFile(file) {
				return invalid
			}
		}
		if old.ClientKey != m.ClientKey || old.Config != m.Config || old.Directory != m.Directory || old.Digest != m.Digest {
			return errors.New("existing initialization differs")
		}
		return verifyGenerated(ctx, root, b, old.Prefix)
	}
	if ring {
		m.Prefix = "generated." + random()
	}
	gen := map[string]config.SecretSource{}
	modes, err := config.ReadManaged(bytes.NewReader(b), config.Defaults{KeyringPrefix: m.Prefix, Generated: gen})
	if err != nil {
		return err
	}
	if err := config.CheckProvisioning(modes, clientKey); err != nil {
		return err
	}
	parent := filepath.Dir(root)
	if os.MkdirAll(parent, 0700) != nil || !trustedParent(root) {
		return invalid
	}
	tmp, err := os.MkdirTemp(parent, ".ap-")
	if err != nil {
		return invalid
	}
	defer os.RemoveAll(tmp)
	op, client := tmp+"/operator/", tmp+"/client/"
	if os.Mkdir(op, 0700) != nil || os.Mkdir(client, 0700) != nil {
		return invalid
	}
	files := map[string][]byte{}
	var stored []config.SecretSource
	defer func() {
		for _, s := range stored {
			secrets.GeneratedKeyring(context.Background(), s, nil)
		}
	}()
	local := func(name string, src config.SecretSource, data []byte) ([]byte, error) {
		if _, ok := gen[name]; !ok {
			return secrets.Resolve(ctx, src)
		}
		if data == nil {
			data = []byte(random())
		}
		if src.Keyring != nil {
			stored = append(stored, src)
			if err := secrets.GeneratedKeyring(ctx, src, data); err != nil {
				return nil, err
			}
		} else {
			files[op+name] = data
		}
		return data, nil
	}
	password := func(name string, s config.SecretSource) error {
		value, e := local(name, s, nil)
		if e != nil {
			return e
		}
		text := strings.TrimSpace(string(value))
		if len(text) < 32 || strings.ContainsAny(text, "\x00\r\n") {
			return invalid
		}
		switch name {
		case "cloud.password", "github.password":
			if _, e = intercept.Password(value); e != nil {
				return e
			}
		case "postgres.password":
			if text == strings.TrimSpace(string(files[client+"postgres.control"])) {
				return invalid
			}
		default:
			if !secrets.ValidBearer(text) {
				return invalid
			}
		}
		files[client+name] = value
		return nil
	}
	server := func(mode, path string, key config.SecretSource, dest string) error {
		if _, ok := gen[mode+".key"]; ok {
			cert, priv, err := issue(mode)
			if err != nil {
				return err
			}
			files[op+mode+".pem"] = cert
			files[client+dest] = cert
			_, err = local(mode+".key", key, priv)
			return err
		}
		pair, err := secrets.Certificate(ctx, path, key)
		if err != nil {
			return err
		}
		// Never copy a PEM bundle that might also contain private material.
		files[client+dest] = public(pair.Leaf)
		return nil
	}
	for _, c := range modes {
		addr := []byte(c.Listen.String())
		switch {
		case c.Cloud != nil:
			files[client+"cloud.addr"] = addr
			if err = server("cloud", c.Cloud.Cert, c.Cloud.Key, "cloud.pem"); err == nil {
				err = password("cloud.password", c.Cloud.Password)
			}
		case c.GitHub != nil:
			files[client+"github.addr"] = addr
			if err = server("github", c.GitHub.Cert, c.GitHub.Key, "github.pem"); err == nil {
				err = password("github.password", c.GitHub.ClientToken)
			}
		case c.Kube != nil:
			k := c.Kube
			if os.Mkdir(client+"kube", 0700) != nil {
				return invalid
			}
			base := client + "kube/" + k.Context
			if err = server("kube", k.Cert, k.Key, "kube/"+k.Context+"-gateway.pem"); err != nil {
				return err
			}
			if k.GenerateClient {
				if clientKey != "" {
					return invalid
				}
				cert, key, e := issue("client")
				if e != nil {
					return e
				}
				files[op+"client.pem"], files[base+".pem"], files[base+".key"] = cert, cert, key
			} else {
				pair, e := secrets.Certificate(ctx, k.Client, config.SecretSource{File: clientKey})
				clientKey = ""
				if e != nil {
					return errors.New("supply matching --client-key for explicit kube client pin")
				}
				priv, e := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
				if e != nil {
					return invalid
				}
				files[base+".pem"], files[base+".key"] = public(pair.Leaf), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv})
			}
			var buf bytes.Buffer
			if err = kube.Write(&buf, c); err != nil {
				return err
			}
			files[client+"kube/config"] = buf.Bytes()
			files[client+"kube.context"] = []byte(k.Context)
		case c.Postgres != nil:
			files[client+"postgres.addr"] = addr
			if err = password("postgres.control", c.Postgres.Control); err == nil {
				err = password("postgres.password", c.Postgres.Password)
			}
		case c.MCP != nil:
			files[client+"mcp.addr"] = addr
			err = password("mcp.token", c.MCP.Token)
		default:
			files[client+"http.addr"] = addr
		}
		if err != nil {
			return err
		}
	}
	if clientKey != "" {
		return errors.New("unexpected kube client key")
	}
	for name := range files {
		m.Files = append(m.Files, strings.TrimPrefix(name, tmp+"/"))
	}
	files[op+"state"], err = json.Marshal(m)
	if err != nil {
		return invalid
	}
	for name, data := range files {
		if !strings.HasPrefix(name, tmp+"/") || os.WriteFile(name, data, 0600) != nil {
			return invalid
		}
	}
	if ctx.Err() != nil || os.Rename(tmp, root) != nil {
		return invalid
	}
	stored = nil
	return nil
}

func public(cert *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

// Repeating init never replaces state. Check only generated credentials,
// without contacting upstream providers or requesting an installation grant.
func verifyGenerated(ctx context.Context, root string, policy []byte, prefix string) error {
	gen := map[string]config.SecretSource{}
	if _, err := config.ReadManaged(bytes.NewReader(policy), config.Defaults{KeyringPrefix: prefix, Generated: gen}); err != nil {
		return err
	}
	for name, source := range gen {
		if mode, ok := strings.CutSuffix(name, ".key"); ok {
			if _, err := secrets.Certificate(ctx, root+"/operator/"+mode+".pem", source); err != nil {
				return invalid
			}
			continue
		}
		daemon, err := secrets.Resolve(ctx, source)
		if err != nil {
			return invalid
		}
		client, err := secrets.Resolve(ctx, config.SecretSource{File: root + "/client/" + name})
		if err != nil || !bytes.Equal(daemon, client) {
			return invalid
		}
	}
	return nil
}
