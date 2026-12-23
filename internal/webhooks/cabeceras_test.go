package webhooks

import (
	"net/http"
	"strings"
	"testing"
)

func TestLasCabecerasDeLaRespuestaVanTapadas(t *testing.T) {
	const address = "https://destino.example.com/h/clave-en-la-ruta"
	h := http.Header{}
	h.Set("Content-Type", "text/plain")
	h.Set("Set-Cookie", "s=1")
	h.Set("Authorization", "x")
	h.Set("X-Api-Key", "x")
	h.Set("X-Echo", "Bearer abc")
	h.Set("X-Path", "vino a "+address)
	h.Set("X-Secret-Seen", "x")
	h.Set("X-Signed-With", "whsec_de_prueba")
	h.Set("Location", "https://otro.example.com/entrar?t=abc")
	h.Set("X-Long", strings.Repeat("a", 2*maxHeaderBytes))
	got := replyHeaders(h, address, "", "whsec_de_prueba")
	if got["Content-Type"] != "text/plain" {
		t.Fatalf("una corriente se enseña: %q", got["Content-Type"])
	}
	for _, name := range []string{"Set-Cookie", "Authorization", "X-Api-Key", "X-Echo", "X-Secret-Seen"} {
		if got[name] != hidden {
			t.Fatalf("%s: %q", name, got[name])
		}
	}
	all := got["X-Path"] + got["X-Signed-With"] + got["Location"]
	for _, leak := range []string{"clave-en-la-ruta", "whsec_de_prueba", "t=abc"} {
		if strings.Contains(all, leak) {
			t.Fatalf("se ve %q en %q", leak, all)
		}
	}
	if len(got["X-Long"]) != maxHeaderBytes {
		t.Fatalf("largo: %d", len(got["X-Long"]))
	}
}
