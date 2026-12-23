package web_test

import (
	"context"
	"strings"
	"testing"
)

// Con cada tecla la paleta mira solo los cambios recientes, y lo dice: lo que no sale puede existir más atrás.
func TestPaletaCambiosRecientes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	seedPaleta(t, e)
	ctx := context.Background()
	if r := paleta(t, e, "zafiro", "", ""); r.Nota != "" {
		t.Errorf("con toda la historia mirada no hay aviso: %q", r.Nota)
	}
	for _, sql := range []string{
		`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		 SELECT id, v.tx, v.tx - 1, 'land', 'bot', v.motive, 't', 'f', 1, false, now() FROM projects,
		        (VALUES (1::bigint, 'Reliquia enterrada'), (10000, 'Reliquia fresca')) v(tx, motive) WHERE slug = 'qx-vitrina'`,
		`UPDATE trunk_index_state SET indexed_tip = 10000 WHERE project_id IN (SELECT id FROM projects WHERE slug = 'qx-vitrina')`,
	} {
		if _, err := e.pool(t).Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, en := range []string{"", "equipo/qx-vitrina"} {
		r := paleta(t, e, "reliquia", en, "")
		got := strings.Join(r.hrefs(), " ")
		mustContain(t, "en "+en, got, "/equipo/qx-vitrina/cambio/10000")
		if strings.Contains(got+" ", "/equipo/qx-vitrina/cambio/1 ") {
			t.Errorf("en %q: miró toda la historia: %s", en, got)
		}
		if r.Nota == "" {
			t.Errorf("en %q: no dice que quedaron cambios sin mirar", en)
		}
	}
	mustContain(t, "dentro del proyecto", strings.Join(paleta(t, e, "reliquia", "equipo/qx-vitrina", "").hrefs(), " "), "/equipo/qx-vitrina/buscar?modo=cambios&q=reliquia")
	// El @N escrito se abre aunque sea antiguo.
	mustContain(t, "@1", strings.Join(paleta(t, e, "qx-vitrina@1", "", "").hrefs(), " "), "/equipo/qx-vitrina/cambio/1")
}
