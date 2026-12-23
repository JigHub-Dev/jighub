package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Cerrar con motivo: se ve en la ficha y en la lista, se filtra, y la original de una duplicada solo se enlaza a quien la ve.
func TestCerrarUnaDiscusionConMotivo(t *testing.T) {
	m := newModEnv(t)
	anon := m.anonimo()
	const base = "/equipo/jig/discusiones"
	for _, title := range []string{"titulo-original", "titulo-copia", "titulo-resuelta"} {
		expect(t, m.other.cpost(t, base, url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"texto"}}), 303)
	}

	// Una duplicada sin original, de sí misma o de una que no existe no se cierra.
	for _, of := range []string{"", "#2", "#99"} {
		expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {"duplicada"}, "duplicada_de": {of}}), 303)
		if d := mustDisc(t, m.owner, 2); d.State != "abierta" {
			t.Fatalf("con %q no se cierra", of)
		}
	}
	expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {"duplicada"}, "duplicada_de": {"#1"}}), 303)
	expect(t, m.other.cpost(t, base+"/3/estado", url.Values{"accion": {"cerrar"}, "motivo": {"resuelta"}}), 303)

	expect(t, anon.get(t, base+"/2"), 200, "Cerrada · Duplicada", `href="`+base+`/1"`, "#1 titulo-original")
	expect(t, anon.get(t, base), 200, "Cerrada · Duplicada", "Cerrada · Resuelta")
	list := expect(t, anon.get(t, base+"?motivo=duplicada"), 200, "titulo-copia", "Cualquier motivo")
	if strings.Contains(list, "titulo-resuelta") || strings.Contains(list, "titulo-original") {
		t.Error("el filtro por motivo deja otras")
	}

	// Volver a cerrar una cerrada no cambia su motivo.
	expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {"desactualizada"}}), 303)
	if d := mustDisc(t, m.owner, 2); d.CloseReason == nil || *d.CloseReason != "duplicate" {
		t.Errorf("motivo = %v", d.CloseReason)
	}

	// Con la original oculta, ni enlace ni número ni título para quien no modera.
	expect(t, m.owner.cpost(t, base+"/1/estado", url.Values{"accion": {"ocultar"}}), 303)
	b := expect(t, anon.get(t, base+"/2"), 200, "Cerrada · Duplicada")
	if strings.Contains(b, "titulo-original") || strings.Contains(b, `href="`+base+`/1"`) || strings.Contains(b, "Duplicada de ") {
		t.Error("la ficha delata la discusión oculta")
	}
	expect(t, m.owner.get(t, base+"/2"), 200, "#1 titulo-original")

	// Reabrir quita el motivo, y quien no modera no puede marcar como copia de una oculta.
	expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"reabrir"}}), 303)
	if d := mustDisc(t, m.owner, 2); d.CloseReason != nil || d.DuplicateOf != nil {
		t.Errorf("abierta conserva el motivo: %v %v", d.CloseReason, d.DuplicateOf)
	}
	expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {"duplicada"}, "duplicada_de": {"1"}}), 303)
	if d := mustDisc(t, m.owner, 2); d.State != "abierta" {
		t.Error("se marcó como copia de una oculta")
	}

	// Sin motivo sigue valiendo.
	expect(t, m.other.cpost(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {""}}), 303)
	if d := mustDisc(t, m.owner, 2); d.State != "cerrada" || d.CloseReason != nil {
		t.Errorf("sin motivo: %s %v", d.State, d.CloseReason)
	}
}
