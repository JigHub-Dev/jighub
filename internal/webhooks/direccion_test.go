package webhooks

import (
	"strings"
	"testing"
)

const flujoTeams = "https://prod-01.westus.logic.azure.com:443/workflows/0123456789abcdef0123456789abcdef/triggers/manual/paths/invoke?api-version=2016-06-01&sig=FIRMA-secreta_123456"

func TestLaDireccionSeTapa(t *testing.T) {
	for raw, want := range map[string]string{
		flujoTeams: "https://prod-01.westus.logic.azure.com:443/…",
		"https://hooks.slack.com/services/T000/B000/abcdefghijklmnop": "https://hooks.slack.com/…",
		"https://discord.com/api/webhooks/1/token":                    "https://discord.com/…",
		"https://ci.example.com/?k=clave-larga":                       "https://ci.example.com/…",
		"https://ci.example.com":                                      "https://ci.example.com",
		"https://ci.example.com/":                                     "https://ci.example.com/",
		"no es una dirección":                                         "…",
	} {
		if got := MaskURL(raw); got != want {
			t.Errorf("MaskURL(%q) = %q, quería %q", raw, got, want)
		}
	}
}

// Un destino que devuelve la dirección en su respuesta no la deja en el historial.
func TestLaRespuestaNoRepiteLaDireccion(t *testing.T) {
	echo := `{"url":"` + flujoTeams + `","path":"/workflows/0123456789abcdef0123456789abcdef/triggers/manual/paths/invoke","sig":"FIRMA-secreta_123456"}`
	got := redact(echo, flujoTeams)
	for _, bad := range []string{"0123456789abcdef", "FIRMA-secreta"} {
		if strings.Contains(got, bad) {
			t.Fatalf("queda %q: %s", bad, got)
		}
	}
	if redact("ok", "https://ci.example.com") != "ok" || redact("a/b", "https://ci.example.com/") != "a/b" {
		t.Fatal("sin secreto no se toca el texto")
	}
}
