package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

// Un registro largo se enseña por el final y dice cómo ir atrás y cómo buscar el error; buscando, salen las líneas con su número.
func TestRegistroPorTramos(t *testing.T) {
	log := "arranca\nerror: falta el módulo\n" + strings.Repeat("relleno de registro\n", 4000) + "fin\n"
	for _, c := range []struct {
		in    windowInput
		tiene []string
		sin   string
	}{
		{windowInput{}, []string{"de 4003.", "4003: fin", "Lo anterior: from_line=", "search=error|FAIL|panic"}, "falta el módulo"},
		{windowInput{Search: "ERROR|panic"}, []string{"casan 1 de 4003", "2: error: falta el módulo", "1: arranca"}, "4003: fin"},
		{windowInput{FromLine: 2, Lines: 2}, []string{"líneas 2 a 3 de 4003", "Sigue: from_line=4."}, "Lo anterior"},
		{windowInput{Search: "no está"}, []string{"ninguna de sus 4003 líneas"}, "1: arranca"},
		{windowInput{FromLine: 9000}, []string{"no hay nada desde la 9000"}, "1: arranca"},
	} {
		tx := newText(context.Background(), textInput{})
		logSlice(tx, "Registro", log, c.in)
		out := tx.finish()
		for _, want := range c.tiene {
			if !strings.Contains(out, want) {
				t.Errorf("%+v: falta %q en:\n%.600s", c.in, want, out)
			}
		}
		if strings.Contains(out, c.sin) || len(out) > taskLogShown+8192 {
			t.Errorf("%+v: sobra %q o pasa de tamaño (%d)", c.in, c.sin, len(out))
		}
	}
}

// wait_for for=task: falta mientras corre y, si falla, dice cómo buscar el error y enseña el final del registro.
func TestEsperarTarea(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000001"
	_, s := newWaitFake(map[string][]waitAnswer{"/task-runs/" + id: oks(`{"run":{"state":"running"}}`)})
	waitSays(t, s, waitForInput{For: "task", ID: id, MaxSeconds: 1}, "Todavía no: falta que termine la tarea")
	_, s = newWaitFake(map[string][]waitAnswer{"/task-runs/" + id: oks(`{"run":{"state":"failed"},"log":"compila\nFAIL: la prueba\n"}`)})
	waitSays(t, s, waitForInput{For: "task", ID: id}, "No se cumplirá: la tarea no salió bien (fallida)", "search=error|FAIL|panic", "FAIL: la prueba")
}
