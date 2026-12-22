package totp

import (
	"strings"
	"testing"
	"time"
)

// Vectores de RFC 6238, apéndice B (SHA-1, secreto "12345678901234567890"). El RFC da 8 dígitos; aquí son los 6
// últimos, porque el truncado a 6 dígitos es el mismo número módulo 10^6.
func TestRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, v := range []struct {
		unix int64
		code string // 8 dígitos del RFC
	}{
		{59, "94287082"}, {1111111109, "07081804"}, {1111111111, "14050471"},
		{1234567890, "89005924"}, {2000000000, "69279037"}, {20000000000, "65353130"},
	} {
		got := Code(secret, Step(time.Unix(v.unix, 0)))
		if want := v.code[2:]; got != want {
			t.Errorf("t=%d: código %s, el RFC da %s", v.unix, got, want)
		}
	}
}

// Vectores de RFC 4226, apéndice D (HOTP, mismo secreto).
func TestRFC4226Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	want := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for i, w := range want {
		if got := Code(secret, int64(i)); got != w {
			t.Errorf("contador %d: %s, quería %s", i, got, w)
		}
	}
}

func TestVerifyWindow(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111109, 0)
	cur := Step(now)
	for _, tc := range []struct {
		name   string
		offset int64
		ok     bool
	}{
		{"paso actual", 0, true}, {"un paso antes", -1, true}, {"un paso después", 1, true},
		{"dos pasos antes", -2, false}, {"dos pasos después", 2, false},
	} {
		step, ok := Verify(secret, Code(secret, cur+tc.offset), now)
		if ok != tc.ok {
			t.Errorf("%s: ok=%v, quería %v", tc.name, ok, tc.ok)
		}
		if ok && step != cur+tc.offset {
			t.Errorf("%s: paso %d, quería %d", tc.name, step, cur+tc.offset)
		}
	}
	if _, ok := Verify(secret, "000000x", now); ok {
		t.Error("aceptó un código mal formado")
	}
	if _, ok := Verify(secret, "", now); ok {
		t.Error("aceptó un código vacío")
	}
}

func TestVerifyAcceptsSeparators(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(59, 0)
	code := Code(secret, Step(now))
	if _, ok := Verify(secret, code[:3]+" "+code[3:], now); !ok {
		t.Error("no aceptó el código escrito con un espacio")
	}
}

func TestSecretRoundTrip(t *testing.T) {
	s, err := NewSecret()
	if err != nil || len(s) != SecretBytes {
		t.Fatalf("NewSecret: %v (%d bytes)", err, len(s))
	}
	enc := EncodeSecret(s)
	if strings.ContainsAny(enc, "=") || len(enc) != 32 {
		t.Errorf("base32 inesperado: %q", enc)
	}
	back, err := DecodeSecret(strings.ToLower(enc[:8]) + " " + enc[8:])
	if err != nil || string(back) != string(s) {
		t.Errorf("DecodeSecret no recupera el secreto: %v", err)
	}
	other, _ := NewSecret()
	if string(other) == string(s) {
		t.Error("dos secretos iguales")
	}
}

func TestURI(t *testing.T) {
	u := URI("jighub", "ana@jig", []byte("12345678901234567890"))
	for _, want := range []string{"otpauth://totp/jighub:ana@jig?", "secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", "issuer=jighub", "digits=6", "period=30", "algorithm=SHA1"} {
		if !strings.Contains(u, want) {
			t.Errorf("falta %q en %s", want, u)
		}
	}
}
