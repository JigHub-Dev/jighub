package claves_test

import (
	"strings"
	"testing"

	"jighub/internal/claves"
	"jighub/internal/tapado"
)

// Las claves se arman aquí, falsas, para que ningún detector las vea escritas en el repositorio.
func TestMarcar(t *testing.T) {
	if !tapado.Puesto() {
		t.Fatal("internal/claves no puso su detector: nada se taparía")
	}
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	pass := "Zq7!" + "mRv2#Lk9pTx4"
	body := strings.Repeat("MIIEowIBAAKCAQEA7x9q", 4)
	for _, text := range []string{
		"arregla el despliegue con " + token + " a mano",
		"asunto\n\n" + `apiKey = "` + pass + `"`,
		"la clave: -----BEGIN " + "PRIVATE KEY-----\n" + body + "\n-----END PRIVATE KEY-----",
		"usa postgres://app:" + pass + "@db.acme.io/app",
		"recortado " + token[:24] + "…\nsigue",
	} {
		got := claves.Marcar(text)
		if !strings.Contains(got, "[clave tapada: ") || strings.Contains(got, pass) || strings.Contains(got, token[4:20]) || strings.Contains(got, body[:20]) {
			t.Errorf("no se tapó: %q", got)
		}
		if claves.Marcar(got) != got {
			t.Errorf("tapar dos veces cambia %q", got)
		}
	}
	if got, want := claves.Marcar("token "+token+" fin"), "token [clave tapada: Token de GitHub] fin"; got != want {
		t.Errorf("marca: %q", got)
	}
	for _, text := range []string{"", "arregla el cálculo de @12\n\nsin claves", "password = os.Getenv(\"DB_PASSWORD\")", "queda a medias…"} {
		if got := claves.Marcar(text); got != text {
			t.Errorf("tapó de más: %q → %q", text, got)
		}
	}
}
