package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/avisoentrada"
)

func TestAvisoDeLaPantallaDeEntrada(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	if page := body(p.visit(t, "/entrar")); strings.Contains(page, "aviso-entrada") {
		t.Fatal("sin aviso puesto no se pinta nada")
	}
	if _, err := avisoentrada.Write(context.Background(), p.q, "Solo personal autorizado.\n<b>Se registra.</b>", nil, audit.Event{ActorKind: "system"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/entrar", "/registro"} {
		page := expect(t, p.visit(t, path), 200, "Solo personal autorizado.", "&lt;b&gt;Se registra.&lt;/b&gt;")
		if strings.Contains(page, "<b>Se registra.</b>") {
			t.Errorf("%s: el aviso es texto, no HTML", path)
		}
	}
}
