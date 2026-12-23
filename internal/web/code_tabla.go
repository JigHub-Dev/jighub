package web

import (
	"net/url"
	"strconv"
)

// Filtrar y ordenar la tabla de un CSV o TSV: todo va en la dirección (?filtro=&en=&orden=&dir=desc&pagina=), sin guardar nada.

// maxTableFilter es el largo máximo, en caracteres, del filtro.
const maxTableFilter = 100

// maxFilterColumns: con más columnas no se ofrece elegir en cuál buscar.
const maxFilterColumns = 100

type tableQuery struct {
	Filter string
	In     int // columna desde 1 en la que se busca Filter; 0: en todas
	Col    int // columna desde 1; 0: el orden del archivo
	Desc   bool
}

func tableQueryOf(v url.Values) tableQuery {
	q := tableQuery{}
	q.Filter, _ = firstRunes(v.Get("filtro"), maxTableFilter)
	if n, err := strconv.Atoi(v.Get("en")); err == nil && n > 0 && q.Filter != "" {
		q.In = n
	}
	if n, err := strconv.Atoi(v.Get("orden")); err == nil && n > 0 {
		q.Col, q.Desc = n, v.Get("dir") == "desc"
	}
	return q
}

// encode es la consulta de la página n; vacía si no hay nada que decir.
func (q tableQuery) encode(n int) string {
	v := url.Values{}
	if q.Filter != "" {
		v.Set("filtro", q.Filter)
		if q.In > 0 {
			v.Set("en", strconv.Itoa(q.In))
		}
	}
	if q.Col > 0 {
		v.Set("orden", strconv.Itoa(q.Col))
		if q.Desc {
			v.Set("dir", "desc")
		}
	}
	if n > 1 {
		v.Set("pagina", strconv.Itoa(n))
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

// header es el enlace del encabezado de la columna col (de menor a mayor, de mayor a menor y otra vez el orden del archivo)
// y cómo se ordena ahora por ella.
func (q tableQuery) header(base string, col int) (href, sort string) {
	next := tableQuery{Filter: q.Filter, In: q.In, Col: col}
	if q.Col == col {
		sort = "ascending"
		next.Desc = true
		if q.Desc {
			sort, next = "descending", tableQuery{Filter: q.Filter, In: q.In}
		}
	}
	return base + next.encode(1), sort
}
