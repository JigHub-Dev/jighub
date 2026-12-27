package terminal

import (
	"bytes"
	"context"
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

func TestAgenteConectarEnInglesNoMezclaIdiomasYAvisaDelClientID(t *testing.T) {
	dir := conSesion(t, "https://jighub.example")
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"agente", "conectar"}, Entrada: strings.NewReader(""), Salida: &out, Errores: &errb,
		Var: func(k string) string {
			switch k {
			case variableConfig:
				return dir
			case "JH_LANG":
				return "en"
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba"})
	if code != 0 {
		t.Fatal(code, errb.String())
	}
	for _, quiero := range []string{"An agent with its own account", "--client-id", "https://jighub.example/ajustes/conectar gives it in full"} {
		if !strings.Contains(out.String(), quiero) {
			t.Errorf("falta %q en:\n%s", quiero, out.String())
		}
	}
	for _, sobra := range []string{"Un agente", "Sin token", "Si esta instalación"} {
		if strings.Contains(out.String(), sobra) {
			t.Errorf("salió en español %q:\n%s", sobra, out.String())
		}
	}
}
