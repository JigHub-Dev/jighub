package config

import (
	"strings"
	"testing"
)

func TestFromEnvDefaultsAndValidation(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("JIGHUB_JIGD_SOCKET", "~/.jig/jigd.sock")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeSingle || c.JigdSocket != "/home/x/.jig/jigd.sock" || c.OrgSlug != "equipo" {
		t.Fatalf("valores por defecto inesperados: %+v", c)
	}
	t.Setenv("JIGHUB_MODE", "raro")
	if _, err := FromEnv(); err == nil {
		t.Fatal("un modo desconocido debe fallar")
	}
	t.Setenv("JIGHUB_MODE", "single")
	t.Setenv("JIGHUB_BASE_URL", "localhost:8080")
	if _, err := FromEnv(); err == nil {
		t.Fatal("una URL base sin esquema debe fallar")
	}
}

func TestSinDireccionDeJigd(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("JIGHUB_JIGD_SOCKET", "")
	t.Setenv("JIGHUB_JIGD_URL", "")
	t.Setenv("JIGHUB_DEV", "false")
	c, err := FromEnv()
	if err != nil || c.JigdSocket != "" || c.ExigeJigd() == nil {
		t.Fatalf("fuera del desarrollo no se adivina ~/.jig: %q %v", c.JigdSocket, err)
	}
	t.Setenv("JIGHUB_DEV", "true")
	c, err = FromEnv()
	if err != nil || c.JigdSocket != "/home/x/.jig/jigd.sock" || c.ExigeJigd() != nil {
		t.Fatalf("en desarrollo se usa ~/.jig: %q %v", c.JigdSocket, err)
	}
}

func TestTrustedProxies(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	c, err := FromEnv()
	if err != nil || len(c.TrustedProxies) != 0 {
		t.Fatalf("sin declarar no hay proxies: %v %v", c.TrustedProxies, err)
	}
	t.Setenv("JIGHUB_TRUSTED_PROXIES", " 127.0.0.1, ::1 ,10.1.2.3/24,::ffff:172.18.0.1 ")
	c, err = FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if want := "127.0.0.1/32 ::1/128 10.1.2.0/24 172.18.0.1/32"; strings.Join(got, " ") != want {
		t.Fatalf("proxies: %v, esperaba %s", got, want)
	}
	// Lo más ancho que entra: las redes privadas, las de un proxy público y una IPv4 escrita como IPv6, que queda en IPv4.
	t.Setenv("JIGHUB_TRUSTED_PROXIES", "10.0.0.0/8,fc00::/7,2400:cb00::/32,::ffff:10.0.0.0/104")
	c, err = FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if want := "10.0.0.0/8 fc00::/7 2400:cb00::/32 10.0.0.0/8"; strings.Join(got, " ") != want {
		t.Fatalf("proxies: %v, esperaba %s", got, want)
	}
	for _, bad := range []string{"caddy", "10.0.0.1:80", "10.0.0.0/33", "0.0.0.0/0", "::/0", "fe80::1%eth0",
		"0.0.0.0/1", "128.0.0.0/7", "::/8", "2000::/7", "fc00::/6", "::ffff:10.0.0.0/64", "::ffff:0.0.0.0/96"} {
		t.Setenv("JIGHUB_TRUSTED_PROXIES", bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("JIGHUB_TRUSTED_PROXIES=%q debe fallar", bad)
		}
	}
}

func TestUpdateCheckURL(t *testing.T) {
	c := Config{Mode: ModeSingle, Billing: "sim", ProjectCreation: "all", Signup: "invite"}
	for address, ok := range map[string]bool{
		"": true, "https://ejemplo.net/jighub.json": true, "http://espejo.interno/v.json": true,
		"ftp://ejemplo.net/v": false, "ejemplo.net/v": false, "https://u:p@ejemplo.net/v": false,
		"https://ejemplo.net/v?id=1": false, "https://ejemplo.net/v#x": false,
	} {
		c.UpdateCheckURL = address
		err := c.validate()
		if got := err == nil || !strings.Contains(err.Error(), "JIGHUB_UPDATE_CHECK_URL"); got != ok {
			t.Errorf("%q: %v", address, err)
		}
	}
}

func TestSinClave(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:p@ss@db:5432/x": "postgres://***@db:5432/x",
		"u:p@host":                    "***@host",
		"https://jighub.example.com":  "https://jighub.example.com",
	} {
		if got := SinClave(in); got != want {
			t.Errorf("SinClave(%q) = %q, no %q", in, got, want)
		}
	}
}
