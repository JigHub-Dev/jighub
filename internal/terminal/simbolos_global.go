package terminal

import (
	"net/url"
	"strconv"
	"strings"
)

// buscar-simbolos: GET /api/v1/search/symbols. No pide proyecto: es para saber en cuál está algo.
func (p *peticion) buscarSimbolos() error {
	if strings.TrimSpace(p.args[0]) == "" {
		return uso("Di el nombre que buscas, o parte de él.")
	}
	q := url.Values{"q": {p.args[0]}}
	for opcion, campo := range map[string]string{"tipo": "kind", "lenguaje": "lang", "org": "org", "en": "in", "despues": "after"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if p.marcas["prefijo"] {
		q.Set("match", "prefix")
	}
	return leer(p, "/api/v1/search/symbols", q, func(x struct {
		Symbols []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			simboloJSON
		} `json:"symbols"`
		More       bool `json:"more"`
		Searched   int  `json:"searched"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Stopped string `json:"stopped"`
		Next    string `json:"next"`
	}) {
		if len(x.Symbols) == 0 {
			p.di("Ninguna definición coincide en los %d proyectos mirados.", x.Searched)
		}
		for _, s := range x.Symbols {
			p.di("%s", partes(linea(s.Org)+"/"+linea(s.Project), linea(s.Path)+":"+strconv.Itoa(s.Line), linea(s.Kind), s.nombre(), linea(s.Sig)))
		}
		if x.More {
			p.di("Algún proyecto tenía más: mira en él con «simbolos».")
		}
		for _, u := range x.Unsearched {
			p.di("Sin mirar %s/%s: %s", linea(u.Org), linea(u.Project), linea(u.Reason))
		}
		if x.Stopped != "" {
			p.di("No se llegó a todos los proyectos.")
		}
		if x.Next != "" {
			p.di("Quedan proyectos: repite con --despues %s", linea(x.Next))
		}
	})
}
