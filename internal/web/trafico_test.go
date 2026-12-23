package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/config"
	"jighub/internal/store"
)

const trafficBrowser = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"

func withTraffic(c *config.Config) { c.Traffic = true }

// open abre una página como un navegador, con las cabeceras que se pidan encima.
func (e *env) open(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("User-Agent", trafficBrowser)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func trafficCount(t *testing.T, e *env, query string) int {
	t.Helper()
	var n int
	if err := e.pool(t).QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTraficoSoloLoVeQuienAdministra(t *testing.T) {
	m := newModEnv(t, withTraffic)
	expect(t, m.owner.open(t, "/equipo/jig/trafico", nil), 200, "Tráfico", "Todavía no hay visitas anotadas", "Los clones y las sincronizaciones de jig no pasan por jighub")
	for nombre, w := range map[string]*httptest.ResponseRecorder{
		"anónimo":  m.anon(t, "/equipo/jig/trafico"),
		"de fuera": m.other.open(t, "/equipo/jig/trafico", nil),
	} {
		if w.Code != http.StatusNotFound || strings.Contains(body(w), "Qué se cuenta") {
			t.Errorf("%s: %d", nombre, w.Code)
		}
	}
	if b := body(m.other.open(t, "/equipo/jig/estadisticas", nil)); strings.Contains(b, "/equipo/jig/trafico") {
		t.Error("el enlace a Tráfico solo se enseña a quien administra")
	}
}

func TestTraficoNoGuardaNadaDeQuienVisita(t *testing.T) {
	m := newModEnv(t, withTraffic)
	ctx := context.Background()
	visitor := &env{h: m.h}
	from := map[string]string{"Referer": "https://noticias.example.org/hilo/77?correo=carla@example.org"}
	expect(t, visitor.open(t, "/equipo/jig/issues?q=busqueda-privada", from), 200)
	expect(t, visitor.open(t, "/equipo/jig/issues", map[string]string{"HX-Request": "true", "HX-Boosted": "true"}), 200)
	expect(t, m.other.open(t, "/equipo/jig/issues", nil), 200) // con sesión: la misma IP y navegador, el mismo visitante

	// Nada de esto cuenta.
	visitor.open(t, "/equipo/jig/issues", map[string]string{"HX-Request": "true"})
	visitor.open(t, "/equipo/jig/issues", map[string]string{"User-Agent": "Mozilla/5.0 (compatible; bingbot/2.0)"})
	visitor.open(t, "/equipo/jig/issues", map[string]string{"User-Agent": "curl/8.4.0"})
	visitor.open(t, "/equipo/jig/no-existe", nil)
	m.agent.open(t, "/equipo/jig/issues", nil)
	m.owner.open(t, "/equipo/jig/trafico", nil)
	m.srv.FlushTraffic(ctx)

	if n := trafficCount(t, m.env, `SELECT coalesce(sum(views), 0)::int FROM traffic_days`); n != 3 {
		t.Errorf("visitas: %d, quiero 3", n)
	}
	if n := trafficCount(t, m.env, `SELECT coalesce(sum(visitors), 0)::int FROM traffic_days`); n != 1 {
		t.Errorf("visitantes: %d, quiero 1", n)
	}

	// Las tablas no tienen dónde guardar quién fue, y lo guardado no lo dice.
	for table, want := range map[string][]string{
		"traffic_days":  {"day", "org_id", "project_id", "views", "visitors"},
		"traffic_items": {"day", "kind", "name", "org_id", "project_id", "views"},
	} {
		var cols []string
		if err := m.pool(t).QueryRow(ctx, `SELECT array_agg(column_name::text) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1`, table).Scan(&cols); err != nil {
			t.Fatal(err)
		}
		slices.Sort(cols)
		if !slices.Equal(cols, want) {
			t.Errorf("%s: columnas %v", table, cols)
		}
	}
	var saved string
	if err := m.pool(t).QueryRow(ctx, `SELECT coalesce(string_agg(kind || ' ' || name, ' | ' ORDER BY kind, name), '') FROM traffic_items`).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != "page /issues | referrer noticias.example.org" {
		t.Errorf("guardado: %q", saved)
	}
	expect(t, m.owner.open(t, "/equipo/jig/trafico", nil), 200, "noticias.example.org", "3 visitas", `href="/equipo/jig/issues"`)
}

func TestTraficoApagado(t *testing.T) {
	m := newModEnv(t) // sin JIGHUB_TRAFFIC
	(&env{h: m.h}).open(t, "/equipo/jig/issues", nil)
	m.srv.FlushTraffic(context.Background())
	if n := trafficCount(t, m.env, `SELECT count(*)::int FROM traffic_days`); n != 0 {
		t.Errorf("apagado no anota: %d", n)
	}
	expect(t, m.owner.open(t, "/equipo/jig/trafico", nil), 200, "El recuento está apagado")
}

func TestTraficoTopesYBorradoDeLoViejo(t *testing.T) {
	m := newModEnv(t, withTraffic)
	ctx := context.Background()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(back int) pgtype.Date { return pgtype.Date{Time: today.AddDate(0, 0, -back), Valid: true} }
	for _, name := range []string{"/a", "/b", "/c", "/d", "/a"} {
		if err := m.q.AddTrafficItem(ctx, store.AddTrafficItemParams{ProjectID: m.proj.ID, Day: day(0), Kind: "page", Name: name, MaxNames: 2, Views: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if n := trafficCount(t, m.env, `SELECT count(*)::int FROM traffic_items`); n != 3 {
		t.Errorf("dos nombres y «otras»: %d filas", n)
	}
	if n := trafficCount(t, m.env, `SELECT coalesce(sum(views), 0)::int FROM traffic_items WHERE name = ''`); n != 2 {
		t.Errorf("en otras: %d", n)
	}

	for _, back := range []int{13, 14, 40} {
		if err := m.q.AddTrafficDay(ctx, store.AddTrafficDayParams{ProjectID: m.proj.ID, Day: day(back), Views: 1, Visitors: 1}); err != nil {
			t.Fatal(err)
		}
		if err := m.q.AddTrafficItem(ctx, store.AddTrafficItemParams{ProjectID: m.proj.ID, Day: day(back), Kind: "referrer", Name: "a.example.org", MaxNames: 2, Views: 1}); err != nil {
			t.Fatal(err)
		}
	}
	m.srv.PurgeTraffic(ctx)
	if n := trafficCount(t, m.env, `SELECT count(*)::int FROM traffic_days`); n != 1 {
		t.Errorf("queda el día 14 contando hoy y nada más viejo: %d", n)
	}
	if n := trafficCount(t, m.env, `SELECT count(*)::int FROM traffic_items WHERE kind = 'referrer'`); n != 1 {
		t.Errorf("procedencias viejas: %d", n)
	}
}
