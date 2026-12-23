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

func TestHoyAcotaAgentesYReversiones(t *testing.T) {
	var agents, reverts []string
	for i := range 32 {
		agents = append(agents, fmt.Sprintf(`{"agent":"bot%02d","changes":1}`, i))
		reverts = append(reverts, fmt.Sprintf(`{"project":"a/b","tx":%d,"reverted_tx":1,"agent":"bot"}`, 100+i))
	}
	agents = append(agents, `{"agent":"zzmalo","changes":1,"reverted":3}`)
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user/today": `{"changes":33,"agents":[` + strings.Join(agents, ",") + `],"reverts":[` + strings.Join(reverts, ",") + `]}`,
	}, &seen)
	out, err := s.todaySummary(ctx, todayInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"zzmalo", "y 3 agentes más", "@119 deshizo", "y 12 reversiones más antiguas"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en:\n%s", w, out)
		}
	}
	if strings.Contains(out, "@120 deshizo") {
		t.Errorf("sobra una reversión:\n%s", out)
	}
}
