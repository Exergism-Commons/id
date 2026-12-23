//go:build pqc_integration

package deploy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This test exercises the actual Caddyfile with an ephemeral loopback listener
// and a locally trusted test certificate. It never uses the production endpoint.
func TestPublicTLSHybridAndClassical(t *testing.T) {
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, "test.pem"), filepath.Join(dir, "test.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("loopback integration runner unavailable: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(source), "id.exergism.org {", "https://localhost:"+port+" {\n\tbind 127.0.0.1\n\ttls "+certPath+" "+keyPath, 1)
	if body == string(source) {
		t.Fatal("unexpected Caddyfile site declaration")
	}
	config := "{\n\tadmin off\n\tauto_https disable_redirects\n\tpersist_config off\n}\n" + body
	configPath := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "caddy", "run", "--config", configPath, "--adapter", "caddyfile")
	cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+dir, "XDG_CONFIG_HOME="+dir)
	logFile, err := os.Create(filepath.Join(dir, "caddy.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	dialer := &net.Dialer{Timeout: time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := dialer.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(dir, "caddy.log"))
			t.Fatalf("Caddy not ready: %v; %s", err, log)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, group := range []tls.CurveID{tls.X25519MLKEM768, tls.X25519} {
		t.Run(group.String(), func(t *testing.T) {
			start := time.Now()
			conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
				ServerName:       "localhost",
				RootCAs:          roots,
				MinVersion:       tls.VersionTLS13,
				MaxVersion:       tls.VersionTLS13,
				CurvePreferences: []tls.CurveID{group},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			state := conn.ConnectionState()
			if state.CurveID != group || state.Version != tls.VersionTLS13 || !state.HandshakeComplete {
				t.Fatalf("unexpected negotiated group or protocol: %v %x", state.CurveID, state.Version)
			}
			t.Logf("negotiated %s with TLS 1.3, elapsed %s", state.CurveID, time.Since(start))
		})
	}
}
