package terminal

import (
	"crypto/tls"
	"errors"
	"strings"
	"testing"
)

func TestCertificadoPropioDiceComoIndicarlo(t *testing.T) {
	got := pistaRed(&tls.CertificateVerificationError{Err: errors.New("x509: certificate signed by unknown authority")})
	if !strings.Contains(got, "SSL_CERT_FILE") {
		t.Error(got)
	}
}
