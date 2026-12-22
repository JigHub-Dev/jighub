package sites

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPase(t *testing.T) {
	s := NewSigner([]byte("maestra"))
	now := time.Unix(1_800_000_000, 0)
	nonce := NewNonce()
	c := Claims{Host: "web--equipo", Project: uuid.New(), User: uuid.New(), Session: uuid.New(), Browser: Challenge(nonce),
		Expires: now.Add(PassTTL)}
	token := s.Seal(KindPass, c)
	got, ok := s.Open(KindPass, token, now)
	if !ok || got.Host != c.Host || got.Project != c.Project || got.User != c.User || got.Session != c.Session || got.Browser != c.Browser {
		t.Fatal(got, ok)
	}
	if !got.BoundTo(nonce) {
		t.Error("su navegador lo canjea")
	}
	// Ni otro navegador, ni quien solo vio la dirección (tiene la huella, no el secreto), ni un pase sin huella.
	for _, other := range []string{"", NewNonce(), got.Browser, nonce + "x"} {
		if got.BoundTo(other) {
			t.Errorf("canjeado con %q", other)
		}
	}
	if (Claims{}).BoundTo("") || (Claims{Browser: Challenge("")}).BoundTo("") {
		t.Error("sin secreto no se canjea nada")
	}
	if _, ok := s.Open(KindPass, token, now.Add(PassTTL)); ok {
		t.Error("un pase caducado no vale")
	}
	if _, ok := s.Open(KindCookie, token, now); ok {
		t.Error("un pase no vale de cookie")
	}
	if _, ok := NewSigner([]byte("otra")).Open(KindPass, token, now); ok {
		t.Error("firmado con otra clave")
	}
	body, sig, _ := strings.Cut(token, ".")
	other := c
	other.Project = uuid.New()
	otherBody, _, _ := strings.Cut(s.Seal(KindPass, other), ".")
	for _, bad := range []string{"", body, body + ".", otherBody + "." + sig, token + "x", strings.Repeat("a", 2000)} {
		if _, ok := s.Open(KindPass, bad, now); ok {
			t.Errorf("admitido: %.60q", bad)
		}
	}
	if _, ok := (Signer{}).Open(KindPass, token, now); ok {
		t.Error("sin clave no se admite nada")
	}
}

func TestTopeDeTrafico(t *testing.T) {
	b := NewBudget(100, time.Hour)
	now := time.Unix(1_800_000_000, 0)
	b.now = func() time.Time { return now }
	first, _, ok := b.Reserve("a", 60)
	if !ok {
		t.Fatal("cabe")
	}
	if _, retry, ok := b.Reserve("a", 60); ok || retry != time.Hour {
		t.Fatal("dos a la vez no pasan el tope", retry, ok)
	}
	if _, _, ok := b.Reserve("b", 60); !ok {
		t.Error("cada clave tiene el suyo")
	}
	first(10) // lo que no salió se devuelve
	if _, _, ok := b.Reserve("a", 90); !ok {
		t.Error("quedaban 90")
	}
	now = now.Add(time.Hour)
	if _, _, ok := b.Reserve("a", 100); !ok {
		t.Error("la ventana siguiente empieza de cero")
	}
}
