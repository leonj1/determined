package main

import (
	"strings"
	"testing"
)

func TestStatusTLSCertAndKeyMustBeProvidedTogether(t *testing.T) {
	if err := validateStatusTLSFlags("cert.pem", ""); err == nil {
		t.Fatal("validateStatusTLSFlags(cert, empty) = nil, want missing-key error")
	}
	if err := validateStatusTLSFlags("", "key.pem"); err == nil {
		t.Fatal("validateStatusTLSFlags(empty, key) = nil, want missing-cert error")
	}
	if err := validateStatusTLSFlags("cert.pem", "key.pem"); err != nil {
		t.Fatalf("validateStatusTLSFlags(cert, key) error = %v, want nil", err)
	}
}

func TestStatusTLSFlagsExitAsUsageErrorWhenUnpaired(t *testing.T) {
	code, output := runCLI(t, "-tls-cert", "cert.pem")
	if code != 2 || !strings.Contains(output, "-tls-key") {
		t.Fatalf("code=%d output=%q, want usage error naming -tls-key", code, output)
	}
}
