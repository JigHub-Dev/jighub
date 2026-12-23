package community_test

import (
	"net/url"
	"testing"
	"time"

	"jighub/internal/community"
)

func TestReadExploreTextFiltros(t *testing.T) {
	q, filtered := community.ReadExploreText("compilador tema:cli lenguaje:go licencia:MIT is:verde is:busca-ayuda actividad:30 orden:nuevos")
	if !filtered || q.Text != "compilador" || q.Topic != "cli" || q.Language != "go" || q.License != "MIT" ||
		!q.GreenOnly || !q.HelpWanted || q.Sort != community.SortNew || q.Active.From.IsZero() {
		t.Fatalf("filtros: %v %+v", filtered, q)
	}
	if q, filtered = community.ReadExploreText("error: no arranca"); filtered || q.Text != "error: no arranca" {
		t.Fatalf("solo texto: %v %+v", filtered, q)
	}
}

// Un parámetro de la URL manda sobre lo escrito en q.
func TestParseExploreQueryParametrosMandan(t *testing.T) {
	q := community.ParseExploreQuery(url.Values{"q": {"lenguaje:go actualizado:>2026-01-01"}, "lenguaje": {"Rust"}, "ayuda": {"1"}})
	if q.Language != "Rust" || !q.HelpWanted || q.Text != "" || !q.Active.From.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v", q)
	}
}

// «Actividad reciente» deja los que movieron su tronco en esos días, y «busca ayuda» no inventa tareas.
func TestExploreFiltersByActivityAndHelp(t *testing.T) {
	e := newEnv(t)
	if got := slugsDe(t, e, community.ParseExploreQuery(url.Values{"actividad": {"7"}})); len(got) != 0 {
		t.Fatalf("sin nada en el tronco: %v", got)
	}
	if got := slugsDe(t, e, community.ParseExploreQuery(url.Values{"ayuda": {"1"}})); len(got) != 0 {
		t.Fatalf("sin tareas libres: %v", got)
	}
	ids, err := e.svc.FilterIDs(e.ctx, nil, community.ExploreQuery{HelpWanted: true})
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("FilterIDs: %v %v", ids, err)
	}
}
