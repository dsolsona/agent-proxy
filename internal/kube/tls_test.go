package kube

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"agent-proxy/internal/config"
)

func TestAssignedClient(t *testing.T) {
	d := t.TempDir()
	issue := func(name, usage string) tls.Certificate {
		t.Helper()
		args := []string{"req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1", "-subj", "/CN=local", "-addext", "basicConstraints=CA:FALSE", "-addext", "extendedKeyUsage=" + usage, "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", d + "/" + name + ".key", "-out", d + "/" + name + ".pem"}
		if err := exec.CommandContext(t.Context(), "openssl", args...).Run(); err != nil {
			t.Fatal(err)
		}
		cert, err := tls.LoadX509KeyPair(d+"/"+name+".pem", d+"/"+name+".key")
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	server := issue("server", "serverAuth")
	assigned := issue("client", "clientAuth")
	other := issue("other", "clientAuth")
	k := config.Kube{Cert: d + "/server.pem", Key: config.SecretSource{File: d + "/server.key"}, Client: d + "/client.pem"}
	cfg, err := ListenerTLS(t.Context(), k)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	s.TLS = cfg
	s.StartTLS()
	defer s.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Leaf)
	for name, certs := range map[string][]tls.Certificate{"absent": nil, "wrong": {other}, "assigned": {assigned}} {
		t.Run(name, func(t *testing.T) {
			transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: certs}}
			defer transport.CloseIdleConnections()
			res, err := (&http.Client{Transport: transport}).Get(s.URL)
			if err != nil {
				if name == "assigned" {
					t.Fatal(err)
				}
				return
			}
			defer res.Body.Close()
			io.Copy(io.Discard, res.Body)
			if name != "assigned" || res.StatusCode != 204 {
				t.Fatal("unexpected access", res.StatusCode)
			}
		})
	}
	for _, path := range []string{d + "/other.key", k.Client} {
		bad := k
		bad.Key.File = path
		if _, err := ListenerTLS(t.Context(), bad); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	k.Client = k.Cert
	if _, err := ListenerTLS(t.Context(), k); err == nil {
		t.Fatal("accepted server as client")
	}
}
