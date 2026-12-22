package web_test

import (
	"strings"
	"testing"
)

func TestVisorTablaFiltroOrden(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{"t.csv": []byte("nombre,edad\nÁlvaro,30\nbea,4\n<b>x</b>,100\n")})
	at := func(q string) string { return body(e.get(t, "/equipo/jig/archivo/t.csv"+q)) }

	b := at("")
	mustContain(t, "sin nada", b, `name="filtro"`, `href="/equipo/jig/archivo/t.csv?orden=2"`, "&lt;b&gt;x&lt;/b&gt;")
	b = at("?orden=2")
	mustContain(t, "ascendente", b, `aria-sort="ascending"`, "dir=desc")
	if i, j := strings.Index(b, ">bea<"), strings.Index(b, ">Álvaro<"); i < 0 || j < 0 || i > j {
		t.Errorf("4 va antes que 30: %d %d", i, j)
	}
	b = at("?orden=2&dir=desc")
	mustContain(t, "descendente", b, `aria-sort="descending"`, `value="desc"`)
	b = at("?filtro=ALVA")
	mustContain(t, "filtro", b, "Álvaro", "1 de 3 filas", "Quitar filtro", `<th scope="row" class="tn">1</th>`)
	mustNotContain(t, "filtro", b, ">bea<")
	b = at("?filtro=%22%3E%3Cscript%3E")
	mustContain(t, "filtro hostil", b, "Ninguna fila contiene")
	mustNotContain(t, "filtro hostil", b, `"><script>`)
	mustContain(t, "columna que no existe", at("?orden=99"), ">bea<")
}
