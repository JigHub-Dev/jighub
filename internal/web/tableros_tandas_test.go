package web_test

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/boards"
)

// Entre una tanda de «Mostrar más» y la siguiente no se pierde ni se repite ningún ítem, en la tabla y en las tarjetas, y se
// llega a todos.
func TestTableroPorTandas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	base := "/equipo/tableros"
	if w := e.post(t, base, url.Values{"titulo": {"Grande"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	const total = 1100
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO board_items (board_id, title, position, added_by)
		SELECT b.id, 'Borrador ' || g, g, 'ana' FROM boards b, generate_series(1, $1::int) g`, total); err != nil {
		t.Fatal(err)
	}
	var cardsView string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM board_views WHERE name = 'Tablero'`).Scan(&cardsView); err != nil {
		t.Fatal(err)
	}

	// follow sigue «Mostrar más» desde first: cada tanda empieza por la anterior, sin repetidos, y la última los trae todos.
	follow := func(first string, size int, read func(page string) (ids []string, more string)) {
		t.Helper()
		var prev []string
		for path, n := first, 0; path != ""; n++ {
			if n > 8 {
				t.Fatalf("%s: «Mostrar más» no termina", first)
			}
			ids, more := read(body(e.get(t, path)))
			seen := map[string]bool{}
			for _, id := range ids {
				if seen[id] {
					t.Fatalf("%s: se repite %s", path, id)
				}
				seen[id] = true
			}
			if n == 0 && len(ids) != size {
				t.Fatalf("%s: la primera tanda trae %d, no %d", path, len(ids), size)
			}
			if len(ids) <= len(prev) || !slices.Equal(ids[:len(prev)], prev) {
				t.Fatalf("%s: la tanda no sigue a la anterior (%d tras %d)", path, len(ids), len(prev))
			}
			prev, path = ids, more
		}
		if len(prev) != total {
			t.Fatalf("%s: se llega a %d de %d", first, len(prev), total)
		}
	}

	row := regexp.MustCompile(`data-fila="([0-9a-f-]{36})"`)
	link := regexp.MustCompile(`<a href="([^"]+)">Mostrar más</a>`)
	table := func(page string) (ids []string, more string) {
		for _, m := range row.FindAllStringSubmatch(page, -1) {
			ids = append(ids, m[1])
		}
		if m := link.FindStringSubmatch(page); m != nil {
			more = html.UnescapeString(m[1])
		}
		return ids, more
	}
	follow(base+"/1", 500, table)

	data := regexp.MustCompile(`data-datos="([^"]*)"`)
	follow(base+"/1?v="+cardsView, 100, func(page string) (ids []string, more string) {
		m := data.FindStringSubmatch(page)
		if m == nil {
			t.Fatal("sin datos del tablero")
		}
		var board struct {
			Columns []struct {
				More string `json:"mas"`
			} `json:"columnas"`
			Cards []struct {
				ID string `json:"id"`
			} `json:"tarjetas"`
		}
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &board); err != nil {
			t.Fatal(err)
		}
		for _, c := range board.Cards {
			ids = append(ids, c.ID)
		}
		for _, c := range board.Columns {
			if c.More != "" {
				more = c.More
			}
		}
		return ids, more
	})

	// El avance de un grupo cuenta también las filas que aún no salen.
	if page := body(e.get(t, base+"/1?f=1&agrupar="+boards.ColStatus)); !strings.Contains(page, "0 de 1100 cerrados") {
		t.Fatal("el grupo no cuenta todos sus ítems")
	}
}
