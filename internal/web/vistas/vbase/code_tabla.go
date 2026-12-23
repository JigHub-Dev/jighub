package vbase

import (
	"net/url"
	"strconv"
)

// maxFilterColumns: con más columnas no se ofrece elegir en cuál buscar.
const maxFilterColumns = 100

type TableQuery struct {
	Filter string
	In     int // columna desde 1 en la que se busca Filter; 0: en todas
	Col    int // columna desde 1; 0: el orden del archivo
	Desc   bool
}

// encode es la consulta de la página n; vacía si no hay nada que decir.
func (q TableQuery) Encode(n int) string {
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
func (q TableQuery) HeaderV(base string, col int) (href, sort string) {
	next := TableQuery{Filter: q.Filter, In: q.In, Col: col}
	if q.Col == col {
		sort = "ascending"
		next.Desc = true
		if q.Desc {
			sort, next = "descending", TableQuery{Filter: q.Filter, In: q.In}
		}
	}
	return base + next.Encode(1), sort
}
