package terminal

import (
	"strings"
	"testing"
)

func TestAgenteConectarEnseñaLasOrdenesSinElToken(t *testing.T) {
	dir := conSesion(t, "https://jighub.example")
	code, out, errs := correr(dir, "agente", "conectar")
	if code != 0 {
		t.Fatal(code, errs)
	}
	for _, quiero := range []string{"claude mcp add --transport http jighub https://jighub.example/mcp", "JIGHUB_TOKEN", "https://jighub.example/ajustes/conectar", "mcp_servers.jighub", "export JIG_AGENT=", "proyecto primeros-pasos", "jig login", "https://jighub.example/dispositivo", "En nombre de", "project.comment", "user.read"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, out)
		}
	}
	if strings.Contains(out, tokenAgente) {
		t.Error("imprimió el token")
	}
}
