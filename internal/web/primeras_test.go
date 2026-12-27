package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestPrimeraContribucionEnEsperaEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	count := func(sql string) (n int) {
		t.Helper()
		if err := m.pool(t).QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Base"}, "body": {"cuerpo"}}), 303)

	// Solo una persona que mantiene la pone.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		w := who.cpost(t, "/equipo/jig/moderacion/primera-contribucion", url.Values{"estado": {"encender"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s no pone la opción: %d", name, w.Code)
		}
	}
	if n := count(`SELECT count(*) FROM first_contribution_holds`); n != 0 {
		t.Fatal("apagado por omisión")
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/primera-contribucion", url.Values{"estado": {"encender"}}), 303)

	// Beto escribe por primera vez: va a la cola y no se publica.
	w := m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"zzretenido comentario"}})
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "/equipo/jig/en-espera") {
		t.Fatalf("beto queda en espera: %d %s", w.Code, w.Header().Get("Location"))
	}
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"zzretenido titulo"}, "body": {"zzretenido cuerpo"}})
	if n := count(`SELECT count(*) FROM issues`); n != 1 {
		t.Fatalf("el issue no se crea: %d", n)
	}
	if n := count(`SELECT count(*) FROM conv_comments WHERE body LIKE '%zzretenido%'`); n != 0 {
		t.Fatalf("el comentario no se guarda: %d", n)
	}
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'pending'`); n != 2 {
		t.Fatalf("en la cola: %d", n)
	}
	for _, path := range []string{"/equipo/jig/issues", "/equipo/jig/issues?q=zzretenido", "/equipo/jig/issues/1"} {
		for name, who := range map[string]*env{"ana": m.owner, "anónimo": {srv: m.srv, h: m.h, q: m.q}} {
			if b := who.get(t, path).Body.String(); strings.Contains(b, "zzretenido comentario") || strings.Contains(b, "zzretenido titulo") {
				t.Errorf("%s enseña lo retenido a %s", path, name)
			}
		}
	}
	anon := &env{srv: m.srv, h: m.h, q: m.q}
	if w := anon.get(t, "/equipo/jig/en-espera"); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "zzretenido") {
		t.Errorf("la cola sin cuenta: %d", w.Code)
	}
	expect(t, m.other.get(t, "/equipo/jig/en-espera"), 200, "zzretenido comentario", "zzretenido titulo")
	queue := expect(t, m.owner.get(t, "/equipo/jig/en-espera"), 200, "zzretenido comentario", "beto")
	// Intro en el motivo no rechaza: el primer botón de envío de ese formulario va apagado.
	if !strings.Contains(queue, envioApagado) {
		t.Error("Intro en el motivo no debe rechazar")
	}

	// Aprobar y rechazar es de personas que mantienen.
	found := regexp.MustCompile(`/equipo/jig/en-espera/([0-9a-f-]{36})/aprobar`).FindStringSubmatch(queue)
	if found == nil {
		t.Fatal("la cola no ofrece aprobar")
	}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		for _, op := range []string{"aprobar", "rechazar"} {
			if w := who.cpost(t, "/equipo/jig/en-espera/"+found[1]+"/"+op, url.Values{}); w.Code != http.StatusForbidden {
				t.Errorf("%s no decide (%s): %d", name, op, w.Code)
			}
		}
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/en-espera/"+found[1]+"/aprobar", url.Values{}), 303)
	if n := count(`SELECT count(*) FROM held_contributions WHERE state = 'approved' AND body = '' AND title = ''`); n != 1 {
		t.Fatalf("aprobado queda vacío: %d", n)
	}

	// Con la opción puesta, quien mantiene no espera.
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"respuesta de ana"}}), 303)
	if n := count(`SELECT count(*) FROM conv_comments WHERE body = 'respuesta de ana'`); n != 1 {
		t.Fatalf("ana publica directo: %d", n)
	}
}
