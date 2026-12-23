package espera

import "testing"

func TestComentario(t *testing.T) {
	if r := Comentario(UnIssue{Number: 3, State: "open", Comments: 2}, 2); r.Falta == "" || r.Hecho != "" || r.Imposible != "" {
		t.Fatalf("sin nada nuevo: %+v", r)
	}
	// El comentario que llega junto al cierre cuenta: se lee antes de dar la espera por perdida.
	if r := Comentario(UnIssue{Number: 3, State: "closed", Comments: 3}, 2); r.Hecho == "" {
		t.Fatalf("comentado y cerrado: %+v", r)
	}
	if r := Comentario(UnIssue{Number: 3, State: "closed", Comments: 2}, 2); r.Imposible == "" {
		t.Fatalf("cerrado sin comentar: %+v", r)
	}
}
