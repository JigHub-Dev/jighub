package webhooks

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Vector fijo: el mismo valor está en internal/webhooks/webhooks_test.go (TestSignVector). Si uno cambia sin el otro, el SDK
// y el servidor dejaron de firmar igual. Calculado con
//
//	hmac.new(b"whsec_vector_fijo", b'1700000000.{"event":"ping","id":"evt_1"}', hashlib.sha256).hexdigest()
const (
	vectorSecret = "whsec_vector_fijo"
	vectorTime   = 1700000000
	vectorBody   = `{"event":"ping","id":"evt_1"}`
	vectorHeader = "t=1700000000,v1=8d06a3b30e564e7fc9b836cf79708e8b4860818ebe87314fa2c013380d9b4c5b"
)

func TestSignVector(t *testing.T) {
	got := Sign(vectorSecret, time.Unix(vectorTime, 0), []byte(vectorBody))
	if got != vectorHeader {
		t.Fatalf("Sign = %q, se esperaba %q", got, vectorHeader)
	}
}

func TestVerify(t *testing.T) {
	at := time.Unix(vectorTime, 0)
	body := []byte(vectorBody)
	now := at.Add(time.Minute)

	if err := Verify(vectorSecret, vectorHeader, body, now, DefaultTolerance); err != nil {
		t.Fatalf("la firma buena falló: %v", err)
	}
	if err := Verify(vectorSecret, vectorHeader, []byte(`{"event":"ping","id":"evt_2"}`), now, DefaultTolerance); !errors.Is(err, ErrMismatch) {
		t.Fatalf("cuerpo distinto: %v", err)
	}
	if err := Verify("otro", vectorHeader, body, now, DefaultTolerance); !errors.Is(err, ErrMismatch) {
		t.Fatalf("otro secreto: %v", err)
	}
	if err := Verify(vectorSecret, vectorHeader, body, at.Add(time.Hour), DefaultTolerance); !errors.Is(err, ErrTimestamp) {
		t.Fatalf("firma vieja: %v", err)
	}
	if err := Verify(vectorSecret, vectorHeader, body, at.Add(-time.Hour), DefaultTolerance); !errors.Is(err, ErrTimestamp) {
		t.Fatalf("firma del futuro: %v", err)
	}
	if err := Verify(vectorSecret, vectorHeader, body, at.Add(24*time.Hour), 0); err != nil {
		t.Fatalf("tolerancia 0 no debe mirar la hora: %v", err)
	}
	for _, bad := range []string{"", "basura", "t=abc,v1=00", "t=1700000000", "v1=00"} {
		if err := Verify(vectorSecret, bad, body, now, DefaultTolerance); !errors.Is(err, ErrMalformed) {
			t.Fatalf("cabecera %q: %v", bad, err)
		}
	}
}

func TestVerifyAcceptsAnyV1DuringRotation(t *testing.T) {
	at := time.Unix(vectorTime, 0)
	body := []byte(vectorBody)
	old := Sign("whsec_viejo", at, body)
	_, oldSig, _ := strings.Cut(old, ",v1=")
	header := vectorHeader + ",v1=" + oldSig
	for _, secret := range []string{vectorSecret, "whsec_viejo"} {
		if err := Verify(secret, header, body, at, DefaultTolerance); err != nil {
			t.Fatalf("secreto %s: %v", secret, err)
		}
	}
	if err := Verify("whsec_otro", header, body, at, DefaultTolerance); !errors.Is(err, ErrMismatch) {
		t.Fatalf("secreto ajeno: %v", err)
	}
}

func TestVerifyRequest(t *testing.T) {
	body := vectorBody
	now := time.Now()
	req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(body))
	req.Header.Set(HeaderSignature, Sign(vectorSecret, now, []byte(body)))
	got, err := VerifyRequest(vectorSecret, req, DefaultTolerance)
	if err != nil || string(got) != body {
		t.Fatalf("VerifyRequest: %q, %v", got, err)
	}

	req = httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(body))
	req.Header.Set(HeaderSignature, Sign(vectorSecret, now.Add(-time.Hour), []byte(body)))
	if _, err := VerifyRequest(vectorSecret, req, DefaultTolerance); !errors.Is(err, ErrTimestamp) {
		t.Fatalf("firma vieja: %v", err)
	}

	big := strings.Repeat("a", maxBody+1)
	req = httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(big))
	req.Header.Set(HeaderSignature, Sign(vectorSecret, now, []byte(big)))
	if _, err := VerifyRequest(vectorSecret, req, DefaultTolerance); err == nil {
		t.Fatal("un cuerpo de más de 1 MiB debía rechazarse")
	}
}
