package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/issues"
)

// /issues pinta una tanda sin contar y pide los recuentos aparte; ni la lista ni los recuentos dicen nada de lo que quien mira
// no puede leer.
func TestIssuesGlobalPorTandasYRecuentoAparte(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	total := issues.PerPage + 1
	for i := 1; i <= total; i++ {
		w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {fmt.Sprintf("tanda %02d", i)}, "body": {"texto"}, "plantilla": {"-"}}, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("crear el %d: %d", i, w.Code)
		}
	}
	newest, oldest := fmt.Sprintf("tanda %02d", total), "tanda 01"
	page := func(path string, has, hasNot []string) {
		t.Helper()
		b := body(e.get(t, path))
		for _, s := range has {
			if !strings.Contains(b, s) {
				t.Fatalf("%s no tiene %q", path, s)
			}
		}
		for _, s := range hasNot {
			if strings.Contains(b, s) {
				t.Fatalf("%s no debería tener %q", path, s)
			}
		}
	}

	// La primera tanda: los más nuevos, el paso a la siguiente y la petición de los recuentos; ningún número todavía.
	page("/issues?q=is:open", []string{newest, "Página 1", "Más antiguos", "solo=cuentas", "Abiertos"},
		[]string{oldest, "Más nuevos", fmt.Sprintf("%d abiertos", total), `class="tab-n"`})
	page("/issues?q=is:open&pagina=2", []string{oldest, "Página 2", "Más nuevos"}, []string{newest, "Más antiguos"})
	// Más allá de la última, y un número de página disparatado: la última.
	for _, p := range []string{"99", "999999999999"} {
		page("/issues?q=is:open&pagina="+p, []string{oldest, "Página 2", "Más nuevos"}, []string{newest, "Más antiguos"})
	}

	// Los recuentos: un fragmento que reemplaza las pestañas y los estados, sin filas.
	counts := "/issues?q=is:open&solo=cuentas"
	page(counts, []string{`id="iss-g-pestanas"`, `id="iss-g-estados"`, `hx-swap-oob="true"`, fmt.Sprintf("%d abiertos", total), "0 cerrados",
		fmt.Sprintf(`<span class="tab-n">%d</span>`, total)}, []string{"<html", "tanda ", "solo=cuentas"})

	// Sin entrar y con el proyecto privado: ni filas ni recuentos.
	anon := *e
	anon.cookie = nil
	visibility := func(v string) {
		t.Helper()
		if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = $1 WHERE slug = 'jig'`, v); err != nil {
			t.Fatal(err)
		}
	}
	visibility("private")
	if b := body(anon.get(t, "/issues?q=is:open")); strings.Contains(b, "tanda ") {
		t.Fatal("un anónimo no ve los issues de un proyecto privado")
	}
	if b := body(anon.get(t, counts)); strings.Contains(b, fmt.Sprintf("%d abiertos", total)) || strings.Contains(b, `class="tab-n"`) {
		t.Fatalf("un anónimo no cuenta los issues de un proyecto privado: %s", b)
	}
	visibility("public")
	if b := body(anon.get(t, counts)); !strings.Contains(b, fmt.Sprintf("%d abiertos", total)) {
		t.Fatalf("con el proyecto público, el anónimo sí los cuenta: %s", b)
	}
	// «yo» sin cuenta: no se cuenta nada de la búsqueda.
	if b := body(anon.get(t, "/issues?q=asignado:yo&solo=cuentas")); !strings.Contains(b, "0 abiertos") {
		t.Fatalf("«yo» sin cuenta: %s", b)
	}
}
