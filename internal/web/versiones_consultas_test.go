package web_test

// La lista de versiones trae los archivos de todas las de la página de una vez: las consultas no crecen con ellas, y cada una
// sigue enseñando los suyos.

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestListaDeVersionesNoConsultaPorCadaVersion(t *testing.T) {
	e, counter := countingEnv(t)
	ctx := context.Background()
	e.login(t)
	const base = "/equipo/jig/versiones"
	// Un borrador, que no prepara archivos por su cuenta, con un descargable listo y un adjunto propios.
	add := func(i int) {
		t.Helper()
		tag := fmt.Sprintf("v%d", i)
		if w := e.postForm(t, base, url.Values{"etiqueta": {tag}, "cambio": {"1"}, "accion": {"borrador"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", tag, w.Code)
		}
		if _, err := e.pl.Exec(ctx, `WITH r AS (SELECT id FROM releases WHERE tag = $1),
			a AS (INSERT INTO release_assets (release_id, format, name, state, size) SELECT id, 'zip', $1 || '.zip', 'ready', 10 FROM r)
			INSERT INTO release_attachments (release_id, name, size, sha256, storage_key, uploaded_by) SELECT id, $1 || '.bin', 5, 'x', 'x', 'ana' FROM r`, tag); err != nil {
			t.Fatal(err)
		}
	}
	visit := func() (map[string]int, string) {
		t.Helper()
		var page string
		by := counter.during(func() {
			w := e.get(t, base)
			if w.Code != http.StatusOK {
				t.Fatalf("lista: %d", w.Code)
			}
			page = body(w)
		})
		return by, page
	}
	add(1)
	visit()
	one, _ := visit()
	for i := 2; i <= 4; i++ {
		add(i)
	}
	visit()
	four, page := visit()
	for i := 1; i <= 4; i++ {
		for _, want := range []string{fmt.Sprintf("v%d.zip", i), fmt.Sprintf("v%d.bin", i)} {
			// Un solo enlace, bajo su versión.
			if n := strings.Count(page, "/versiones/v"+fmt.Sprint(i)+"/descargar/"+want); n != 1 {
				t.Errorf("%s: %d enlaces", want, n)
			}
		}
	}
	t.Logf("1 versión: %d consultas; 4 versiones: %d", total(one), total(four))
	if total(four) > total(one) {
		for _, name := range slices.Sorted(maps.Keys(four)) {
			if four[name] != one[name] {
				t.Errorf("%s: %d -> %d", name, one[name], four[name])
			}
		}
	}
}
