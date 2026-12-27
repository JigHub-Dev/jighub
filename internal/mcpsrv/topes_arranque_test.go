package mcpsrv

import (
	"fmt"
	"strings"
	"testing"
)

// my_work es lo primero de cada sesión: lo vacío no ocupa líneas y lo largo dice con qué seguir.
func TestMiTrabajoSinSeccionesVaciasYConTopes(t *testing.T) {
	var orgs []string
	for i := range 25 {
		orgs = append(orgs, fmt.Sprintf(`{"slug":"org%02d","role":"owner"}`, i))
	}
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user":      `{"handle":"ana","kind":"user","orgs":[` + strings.Join(orgs, ",") + `]}`,
		"GET /api/v1/proposals": `{"data":[{}],"next_cursor":"sig"}`,
	}, &seen)
	out, err := s.myWork(ctx, myWorkInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"org19", "y 5 más (list_organizations)", "Tienes más propuestas sin mirar aquí", "No ves ningún proyecto."} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en:\n%s", w, out)
		}
	}
	for _, w := range []string{"org20", "Issues abiertos", "Proyectos:", "Proyectos en rojo", "Avisos:"} {
		if strings.Contains(out, w) {
			t.Errorf("sobra %q en:\n%s", w, out)
		}
	}
}
