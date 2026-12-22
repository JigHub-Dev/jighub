package web_test

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// El inicio enseña hasta 3 fijadas y los anuncios de los últimos 30 días, sin las ocultas, también a quien llega sin cuenta.
func TestInicioEnsenaFijadasYAnuncios(t *testing.T) {
	m := newModEnv(t)
	anon := m.anonimo()
	const inicio = "/equipo/jig/"
	if b := expect(t, anon.get(t, inicio), 200); strings.Contains(b, "inicio-avisos") {
		t.Error("sin nada que enseñar no se pinta nada")
	}

	abrir := func(categoria, titulo string) {
		t.Helper()
		expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {categoria}, "titulo": {titulo}, "texto": {"texto"}}), 303)
	}
	accion := func(n int, que string) {
		t.Helper()
		expect(t, m.owner.cpost(t, "/equipo/jig/discusiones/"+strconv.Itoa(n)+"/estado", url.Values{"accion": {que}}), 303)
	}
	abrir("general", "fijada-uno")      // 1
	abrir("general", "fijada-dos")      // 2
	abrir("general", "fijada-tres")     // 3
	abrir("anuncios", "anuncio-fijado") // 4
	abrir("anuncios", "anuncio-nuevo")  // 5
	abrir("anuncios", "anuncio-viejo")  // 6
	abrir("anuncios", "anuncio-oculto") // 7
	abrir("general", "charla-suelta")   // 8
	for n := 1; n <= 4; n++ {
		accion(n, "fijar")
	}
	accion(7, "ocultar")
	if _, err := m.pool(t).Exec(context.Background(), `UPDATE discussions SET created_at = now() - interval '31 days', last_activity_at = now() - interval '31 days'
		WHERE project_id = $1 AND number = 6`, m.proj.ID); err != nil {
		t.Fatal(err)
	}

	for quien, e := range map[string]*env{"sin cuenta": anon, "quien modera": m.owner} {
		b := expect(t, e.get(t, inicio), 200, "inicio-avisos", "fijada-dos", "fijada-tres", "anuncio-nuevo", `href="/equipo/jig/discusiones/5"`)
		if n := strings.Count(b, "anuncio-fijado"); n != 1 {
			t.Errorf("%s: el anuncio fijado sale %d veces", quien, n)
		}
		// «fijada-uno» es la cuarta por actividad: pasa del tope.
		for _, no := range []string{"fijada-uno", "anuncio-viejo", "anuncio-oculto", "charla-suelta"} {
			if strings.Contains(b, no) {
				t.Errorf("%s: no debía salir %s", quien, no)
			}
		}
	}

	if _, err := m.pool(t).Exec(context.Background(), `UPDATE projects SET discussions_on = false WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, anon.get(t, inicio), 200); strings.Contains(b, "inicio-avisos") {
		t.Error("con las discusiones apagadas no se pinta")
	}
}
