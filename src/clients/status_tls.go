package clients

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"
)

// generateStatusTLSCertificate creates an ephemeral self-signed leaf
// certificate for a status server bound beyond loopback. It includes localhost
// and the machine's interface addresses so the printed fingerprint can be
// compared with the certificate the browser presents.
func generateStatusTLSCertificate(bindHost string) (tls.Certificate, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate status server TLS key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate status server certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial = big.NewInt(1)
	}
	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "determined status page"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              statusCertificateNames(bindHost),
		IPAddresses:           statusCertificateIPs(bindHost),
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create status server TLS certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: privateKey}, nil
}

func statusCertificateNames(bindHost string) []string {
	names := []string{"localhost"}
	if bindHost == "" || net.ParseIP(bindHost) != nil || strings.EqualFold(bindHost, "localhost") {
		return names
	}
	return append(names, bindHost)
}

func statusCertificateIPs(bindHost string) []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	appendIP := func(ip net.IP) {
		if ip == nil || ip.IsUnspecified() {
			return
		}
		for _, existing := range ips {
			if existing.Equal(ip) {
				return
			}
		}
		ips = append(ips, ip)
	}
	appendIP(net.ParseIP(bindHost))
	if addresses, err := net.InterfaceAddrs(); err == nil {
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok {
				appendIP(network.IP)
			}
		}
	}
	return ips
}

func statusTLSCertificateConfig(certificate tls.Certificate) (*tls.Config, string, error) {
	if len(certificate.Certificate) == 0 {
		return nil, "", fmt.Errorf("status server TLS certificate is empty")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return nil, "", fmt.Errorf("parse status server TLS certificate: %w", err)
	}
	certificate.Leaf = leaf
	digest := sha256.Sum256(certificate.Certificate[0])
	config := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
	}
	return config, hex.EncodeToString(digest[:]), nil
}

// pinnedTLSConfig authenticates a server solely by comparing its presented
// leaf certificate with the SHA-256 fingerprint recorded when the session
// started. This keeps self-signed TLS sessions from being silenced by disabling
// verification globally.
func pinnedTLSConfig(fingerprint string) (*tls.Config, error) {
	expected, err := hex.DecodeString(strings.TrimSpace(fingerprint))
	if err != nil || len(expected) != sha256.Size {
		return nil, fmt.Errorf("invalid TLS certificate fingerprint")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// The exact leaf certificate pin in VerifyPeerCertificate replaces
		// CA-chain and hostname verification for this loopback session.
		InsecureSkipVerify: true, //nolint:gosec // identity is verified by the pinned fingerprint callback
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("server presented no TLS certificate")
			}
			sum := sha256.Sum256(rawCerts[0])
			if subtle.ConstantTimeCompare(sum[:], expected) != 1 {
				return fmt.Errorf("TLS certificate fingerprint mismatch")
			}
			return nil
		},
	}, nil
}

func pinnedHTTPClient(fingerprint string) (*http.Client, error) {
	config, err := pinnedTLSConfig(fingerprint)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.TLSClientConfig = config
	return &http.Client{Transport: transport}, nil
}
