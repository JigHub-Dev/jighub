package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/arranque"
	"jighub/internal/config"
	"jighub/internal/secretbox"
)

func codigoDeAlta(t *testing.T, carpeta string) string {
	t.Helper()
	master, err := secretbox.LoadExistingMasterKey("", carpeta)
	if err != nil {
		t.Fatal(err)
	}
	return arranque.CodigoRegistro(master)
}

// La primera cuenta solo se crea con el código del servidor; al crearla, la carpeta de datos queda apuntada.
func TestLaPrimeraCuentaPideElCodigoDelServidor(t *testing.T) {
	var carpeta string
	p := newPuerta(t, "open", false, false, func(c *config.Config) { carpeta = c.DataDir })
	codigo := codigoDeAlta(t, carpeta)
	for que, cuerpo := range map[string]map[string]string{
		"sin código": {"handle": "carmen"},
		"otro":       {"handle": "carmen", "codigo": strings.Repeat("0", len(codigo))},
		"a medias":   {"handle": "carmen", "codigo": codigo[:len(codigo)-1]},
	} {
		body, _ := json.Marshal(cuerpo)
		if w := p.sendJSON(t, "/registro/inicio", body); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", que, w.Code, w.Body.String())
		}
	}
	if arranque.Marcada(carpeta) {
		t.Fatal("sin cuentas no se apunta nada")
	}
	w := p.visit(t, "/registro?codigo="+codigo)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="codigo"`) || !strings.Contains(w.Body.String(), `value="`+codigo+`"`) {
		t.Fatalf("la dirección del registro del servidor trae el código puesto: %d %s", w.Code, w.Body.String())
	}
	w = register(t, p, "/registro/inicio", "/registro/fin", map[string]string{"handle": "carmen", "codigo": " " + strings.ToUpper(codigo) + " "})
	if w.Code != 200 || !arranque.Marcada(carpeta) {
		t.Fatalf("alta: %d %s", w.Code, w.Body.String())
	}
}
