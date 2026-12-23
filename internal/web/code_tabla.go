package web

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"net/url"
	"strconv"
)

// Filtrar y ordenar la tabla de un CSV o TSV: todo va en la dirección (?filtro=&en=&orden=&dir=desc&pagina=), sin guardar nada.

// maxTableFilter es el largo máximo, en caracteres, del filtro.
const maxTableFilter = 100

func tableQueryOf(v url.Values) vbase.TableQuery {
	q := vbase.TableQuery{}
	q.Filter, _ = vcodigo.FirstRunes(v.Get("filtro"), maxTableFilter)
	if n, err := strconv.Atoi(v.Get("en")); err == nil && n > 0 && q.Filter != "" {
		q.In = n
	}
	if n, err := strconv.Atoi(v.Get("orden")); err == nil && n > 0 {
		q.Col, q.Desc = n, v.Get("dir") == "desc"
	}
	return q
}
