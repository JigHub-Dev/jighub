package web_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

var etiquetaHTML = regexp.MustCompile(`<[^>]*>`)

// atascados son las entradas del panel «Atascado», cada una en texto: motivo, quién, desde cuándo y título.
func atascados(page string) []string {
	_, panel, ok := strings.Cut(page, "<h2>Atascado (")
	if !ok {
		return nil
	}
	panel, _, _ = strings.Cut(panel, "</section>")
	var out []string
	for _, li := range strings.Split(panel, "<li>")[1:] {
		out = append(out, strings.Join(strings.Fields(etiquetaHTML.ReplaceAllString(li, " ")), " "))
	}
	return out
}

// Arriba del Enjambre, un miembro ve lo atascado: la carpeta parada y la que dejó de latir, no la que compila ni la activa.
func TestSwarmPageShowsWhatIsStuckFirst(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("jig", map[string]string{"a.txt": "a\n"})
	socket := dobleRespuestas(t, jd.Socket, map[string]func() any{
		"folders": func() any {
			return map[string]any{"project": "jig", "tip": 1, "folders": filasPresencia(), "trunk": map[string]any{"tip": 1, "green": 1}}
		},
		"board": func() any {
			return map[string]any{"project": "jig", "now_ms": time.Now().UnixMilli(), "folders": filasPresencia(), "approvals": map[string]any{"pending": 0}}
		},
	})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	for _, ruta := range []string{"/equipo/jig/enjambre", "/equipo/jig/enjambre/vivo"} {
		b := body(e.get(t, ruta))
		lista := atascados(b)
		for _, quiero := range [][2]string{{"Parado", "tarea de quieto"}, {"Sin latido", "tarea de lejano"}} {
			if !slices.ContainsFunc(lista, func(x string) bool { return strings.Contains(x, quiero[0]) && strings.Contains(x, quiero[1]) }) {
				t.Errorf("%s: falta %q con %q en lo atascado", ruta, quiero[0], quiero[1])
			}
		}
		if len(lista) != 2 {
			t.Errorf("%s: en lo atascado van 2 entradas y hay %d:\n%s", ruta, len(lista), strings.Join(lista, "\n"))
		}
		mustNotContain(t, ruta, b, "Espera a una persona (", "Nada atascado")
	}

	// «¿Listo para esta noche?»: lo mismo, con lo que lo va a parar.
	b := body(e.get(t, "/equipo/jig/enjambre/listo?horas=8"))
	mustContain(t, "listo", b, "¿Listo para esta noche?", "No está listo", "La cola está vacía", "Sin latido", "próximas 8 horas")
}
