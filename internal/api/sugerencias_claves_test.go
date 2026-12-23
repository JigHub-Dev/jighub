package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Una sugerencia que mete una clave no se aplica sin confirmarla, igual que escribirla.
func TestAplicarUnaSugerenciaConUnaClaveSeDetiene(t *testing.T) {
	a := newAutoAPI(t)
	comentar := a.token(t, a.diego, a.diego, authz.ProjectRead, authz.ProjectComment)
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	if code, o, _ := a.send("POST", autoBase+"/1/comments", comentar, "{\"body\":\"```suggestion\\nclave = "+key+"\\n```\",\"path\":\"docs/guia.md\",\"side\":\"new\",\"line\":1}"); code != 201 {
		t.Fatalf("sugerir: %d %v", code, o)
	}
	_, o, _, _ := a.get(autoBase+"/1/suggestions", a.betoTok)
	sg := o["suggestions"].([]any)[0].(map[string]any)
	pick := `{"version":1,"suggestions":[{"id":"` + sg["id"].(string) + `","rev":1}]`
	if code, o, _ := a.send("POST", autoBase+"/1/suggestions", a.betoTok, pick+`}`); code != 422 || errCode(o) != "possible_secret" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	if pr := a.pr(a.pub); pr.Rev != 1 {
		t.Fatalf("la propuesta cambió: versión %d", pr.Rev)
	}
	if code, o, _ := a.send("POST", autoBase+"/1/suggestions", a.betoTok, pick+`,"allow_secrets":["docs/guia.md"]}`); code != 200 || o["version"] != float64(2) {
		t.Fatalf("confirmada: %d %v", code, o)
	}
}
