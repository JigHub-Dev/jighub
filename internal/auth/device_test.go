package auth_test

import (
	"testing"

	"jighub/internal/auth"
)

func TestParseDevice(t *testing.T) {
	cases := []struct {
		name, ua, label, family string
		mobile                  bool
	}{
		{"chrome en Windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome 131 en Windows", "Chrome|Windows", false},
		{"edge se anuncia como Chrome y Safari", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.2903.51", "Edge 131 en Windows", "Edge|Windows", false},
		{"opera", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 OPR/115.0.0.0", "Opera 115 en Windows", "Opera|Windows", false},
		{"firefox en Linux", "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0", "Firefox 132 en Linux", "Firefox|Linux", false},
		{"safari en macOS", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15", "Safari 17 en macOS", "Safari|macOS", false},
		{"chrome en macOS con Mac OS X en el texto", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome 131 en macOS", "Chrome|macOS", false},
		{"safari en iPhone", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1", "Safari 17 en iOS", "Safari|iOS", true},
		{"chrome en iPhone", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 Mobile/15E148 Safari/604.1", "Chrome 131 en iOS", "Chrome|iOS", true},
		{"safari en iPad", "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1", "Safari 17 en iPadOS", "Safari|iPadOS", true},
		{"chrome en Android (Linux no gana a Android)", "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome 131 en Android", "Chrome|Android", true},
		{"samsung internet", "Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0.0.0 Mobile Safari/537.36", "Samsung Internet 26 en Android", "Samsung Internet|Android", true},
		{"chromeos", "Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome 131 en ChromeOS", "Chrome|ChromeOS", false},
		{"curl no tiene sistema", "curl/8.7.1", "curl 8", "curl|", false},
		{"cliente Go", "Go-http-client/2.0", "Cliente Go 2", "Cliente Go|", false},
		{"vacío", "", "Navegador desconocido", "Navegador desconocido|", false},
		{"basura", "???", "Navegador desconocido", "Navegador desconocido|", false},
	}
	for _, c := range cases {
		d := auth.ParseDevice(c.ua)
		if d.Label() != c.label || d.Family() != c.family || d.Mobile != c.mobile {
			t.Errorf("%s: label %q (se esperaba %q), familia %q (%q), móvil %v (%v)", c.name, d.Label(), c.label, d.Family(), c.family, d.Mobile, c.mobile)
		}
	}
}

// La huella no cambia con la versión del navegador, y sí con el navegador, el sistema o la red.
func TestHuellaDeDispositivo(t *testing.T) {
	ua := func(v string) string {
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + v + ".0.0.0 Safari/537.36"
	}
	base := auth.Fingerprint(auth.ParseDevice(ua("130")), "203.0.113.5")
	if got := auth.Fingerprint(auth.ParseDevice(ua("131")), "203.0.113.77"); got != base {
		t.Errorf("otra versión y otra IP de la misma /24 son el mismo dispositivo: %q contra %q", got, base)
	}
	for name, got := range map[string]string{
		"otra red":       auth.Fingerprint(auth.ParseDevice(ua("130")), "203.0.114.5"),
		"otro SO":        auth.Fingerprint(auth.ParseDevice("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36"), "203.0.113.5"),
		"otro navegador": auth.Fingerprint(auth.ParseDevice("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:132.0) Gecko/20100101 Firefox/132.0"), "203.0.113.5"),
	} {
		if got == base {
			t.Errorf("%s debe cambiar la huella", name)
		}
	}
}

func TestPrefijoDeRed(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.77":                      "203.0.113.0/24",
		"2001:db8:abcd:12:aaaa:bbbb:cccc:1": "2001:db8:abcd::/48",
		"::ffff:198.51.100.9":               "198.51.100.0/24",
		"":                                  "",
		"no-es-una-ip":                      "",
	} {
		if got := auth.NetPrefix(ip); got != want {
			t.Errorf("NetPrefix(%q) = %q, se esperaba %q", ip, got, want)
		}
	}
}
