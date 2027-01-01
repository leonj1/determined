package tests

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
	"determined/src/services"
)

// TestRemoteBindServesStatusPageOverTLS proves the fix for issue #46: when the
// status server is opted beyond loopback, it no longer serves session data over
// cleartext HTTP but generates a self-signed certificate and serves HTTPS.
func TestRemoteBindServesStatusPageOverTLS(t *testing.T) {
	source := newFakePlanStatusSource(models.PlanSessionStatus{Goal: "private goal"})
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{}).
		WithBindHost("0.0.0.0")
	if err := server.Start(); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}
	defer shutdown(t, server)

	if !strings.HasPrefix(server.URL(), "https://localhost:") {
		t.Fatalf("URL() = %q, want an HTTPS localhost URL for a non-loopback bind", server.URL())
	}
	if !server.TLS() {
		t.Fatal("TLS() = false, want true for a non-loopback bind")
	}
	fingerprint := server.CertificateFingerprint()
	if len(fingerprint) != sha256.Size*2 {
		t.Fatalf("CertificateFingerprint() = %q, want a %d-character SHA-256 hex digest", fingerprint, sha256.Size*2)
	}
	assertCleartextRejected(t, fmt.Sprintf("http://127.0.0.1:%d/", server.Port()))

	response, err := server.Client().Get(server.URL())
	if err != nil {
		t.Fatalf("HTTPS GET %s: %v", server.URL(), err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read HTTPS page: %v", err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get(clients.StatusPageHeader) != "1" {
		t.Fatalf("HTTPS GET status/header = %d/%q, want 200/%q", response.StatusCode, response.Header.Get(clients.StatusPageHeader), "1")
	}
	if response.TLS == nil || response.TLS.Version < tls.VersionTLS12 {
		t.Fatalf("GET response TLS = %+v, want a TLS 1.2+ connection", response.TLS)
	}
	if strings.Contains(string(body), "{{SESSION_TOKEN}}") {
		t.Fatal("HTTPS page still contains the placeholder session token")
	}
}

// TestConfiguredCertificateServesHTTPS proves --tls-cert/--tls-key style
// configuration serves HTTPS with the supplied certificate and reports its
// fingerprint for verification.
func TestConfiguredCertificateServesHTTPS(t *testing.T) {
	certPath, keyPath, certDER := writeStatusTestCertificate(t)
	server := clients.NewPlanStatusServer(
		newFakePlanStatusSource(models.PlanSessionStatus{}), &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{}).
		WithTLS(certPath, keyPath)
	if err := server.Start(); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}
	defer shutdown(t, server)

	if !strings.HasPrefix(server.URL(), "https://localhost:") {
		t.Fatalf("URL() = %q, want HTTPS when a certificate is configured", server.URL())
	}
	digest := sha256.Sum256(certDER)
	if got, want := server.CertificateFingerprint(), hex.EncodeToString(digest[:]); got != want {
		t.Fatalf("CertificateFingerprint() = %q, want %q", got, want)
	}
	assertCleartextRejected(t, fmt.Sprintf("http://127.0.0.1:%d/", server.Port()))
	response, err := server.Client().Get(server.URL())
	if err != nil {
		t.Fatalf("HTTPS GET %s: %v", server.URL(), err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.TLS == nil {
		t.Fatalf("HTTPS GET status/TLS = %d/%v, want 200 and TLS", response.StatusCode, response.TLS)
	}
}

func TestTLSRequiresBothCertificateAndKey(t *testing.T) {
	server := clients.NewPlanStatusServer(
		newFakePlanStatusSource(models.PlanSessionStatus{}), &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{}).
		WithTLS("cert.pem", "")
	if err := server.Start(); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("Start() error = %v, want a missing-key TLS error", err)
	}
}

// TestTLSSessionSupportsSessionLocatorAndChat proves the -link and -chat
// client paths authenticate a TLS session by its persisted certificate pin.
func TestTLSSessionSupportsSessionLocatorAndChat(t *testing.T) {
	certPath, keyPath, _ := writeStatusTestCertificate(t)
	source := newChatStatusSource(chatSnapshot())
	clock := serverClock{t: time.Date(2026, 7, 21, 10, 2, 0, 0, time.UTC)}
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, clock).
		WithTLS(certPath, keyPath).
		WithChatResponder(services.NewChatService(source, clock))
	if err := server.Start(); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}
	defer shutdown(t, server)

	record := models.SessionRecord{
		PID: 4242, Port: server.Port(),
		TLS: true, CertFingerprint: server.CertificateFingerprint(),
	}
	wantURL := fmt.Sprintf("https://localhost:%d/", server.Port())
	if got := record.URLFor(); got != wantURL {
		t.Fatalf("URLFor() = %q, want %q", got, wantURL)
	}
	records := &fakeSessionRecordStore{record: record, present: true}
	processes := &fakeProcessProbe{alive: map[int]bool{4242: true}}
	probe := clients.NewHttpStatusPageProbe(2 * time.Second)
	link, err := services.NewSessionLocator(records, processes, probe).Locate()
	if err != nil {
		t.Fatalf("Locate() error = %v, want nil", err)
	}
	if link.CertFingerprint != server.CertificateFingerprint() {
		t.Fatalf("link fingerprint = %q, want %q", link.CertFingerprint, server.CertificateFingerprint())
	}
	var output bytes.Buffer
	client := services.NewChatClient(fixedChatLocator{link: link}, clients.NewWebSocketDialer(), strings.NewReader(""), &output, time.Second)
	if err := client.Ask(context.Background(), "status"); err != nil {
		t.Fatalf("Ask() over pinned wss error = %v, want nil", err)
	}
	if !strings.Contains(output.String(), "2 of 3") {
		t.Fatalf("chat output = %q, want the status reply", output.String())
	}
}

func TestPinnedChatRejectsWrongCertificateFingerprint(t *testing.T) {
	certPath, keyPath, _ := writeStatusTestCertificate(t)
	source := newChatStatusSource(chatSnapshot())
	clock := serverClock{t: time.Date(2026, 7, 21, 10, 2, 0, 0, time.UTC)}
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, clock).
		WithTLS(certPath, keyPath).
		WithChatResponder(services.NewChatService(source, clock))
	if err := server.Start(); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}
	defer shutdown(t, server)

	url := strings.Replace(server.URL(), "https://", "wss://", 1) + "chat"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := clients.DialWebSocketPinned(ctx, url, strings.Repeat("00", sha256.Size)); err == nil {
		t.Fatal("DialWebSocketPinned() with the wrong fingerprint succeeded, want certificate verification failure")
	}
}

func assertCleartextRejected(t *testing.T, url string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(url)
	if err == nil {
		response.Body.Close()
		t.Fatalf("cleartext GET %s succeeded with status %d, want TLS-only listener", url, response.StatusCode)
	}
}

func writeStatusTestCertificate(t *testing.T) (string, string, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatalf("generate test serial: %v", err)
	}
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create test certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal test key: %v", err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath, der
}
