package auth_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/auth"
)

// ssoActivo contesta si hay un SSO activo.
type ssoActivo bool

func (s ssoActivo) AnyActiveSSOConnection(context.Context, bool) (bool, error) { return bool(s), nil }

// Con una IP solo se arranca si hay con qué entrar.
func TestConUnaIPSinProveedorNoArranca(t *testing.T) {
	for _, c := range []struct {
		base                string
		github, google, sso bool
		arranca             bool
	}{
		{base: "https://192.168.1.10"},
		{base: "https://[fd00::1]"},
		{base: "https://192.168.1.10", github: true, arranca: true},
		{base: "https://192.168.1.10", google: true},
		{base: "https://[fd00::1]", google: true},
		{base: "http://127.0.0.1:8080", google: true, arranca: true},
		{base: "http://[::1]:8080", google: true, arranca: true},
		{base: "https://192.168.1.10", sso: true, arranca: true},
		{base: "https://equipo.local", arranca: true},
		{base: "http://localhost:8080", arranca: true},
	} {
		err := auth.CheckWayIn(context.Background(), ssoActivo(c.sso), c.base, c.github, c.google, false)
		if (err == nil) != c.arranca || err != nil && !errors.Is(err, auth.ErrSinFormaDeEntrar) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestConUnaIPNoHayPasskeys(t *testing.T) {
	for base, ip := range map[string]bool{
		"https://192.168.1.10": true, "https://10.0.0.5:8443": true, "https://[fd00::1]": true, "http://127.0.0.1:8080": true,
		"https://jighub.empresa.internal": false, "http://localhost:8080": false,
	} {
		s, err := auth.New(nil, nil, base, true)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if auth.IPAddress(base) != ip || s.Passkeys() == ip {
			t.Errorf("%s: IPAddress=%v Passkeys=%v", base, auth.IPAddress(base), s.Passkeys())
		}
		if ip {
			if _, _, err := s.BeginLogin(context.Background()); !errors.Is(err, auth.ErrSinPasskeys) {
				t.Errorf("%s: entrar con passkey dio %v", base, err)
			}
		}
	}
}
