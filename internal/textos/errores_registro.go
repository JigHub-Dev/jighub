package textos

// Muchos fallos salen de un texto que ya está declarado en los dos idiomas (el de una pantalla o el de una capa) y que la API
// da en español. Para no repetirlo en su catálogo, se busca también entre todo lo declarado.

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"jighub/internal/idioma"
)

type registroFrase [2]string // inglés y español

func (r registroFrase) En(l idioma.Lengua) string {
	if l == idioma.ES {
		return r[1]
	}
	return r[0]
}

// registroMinimo: una forma con menos texto propio casaría con cualquier cosa.
const registroMinimo = 12

var registro = sync.OnceValues(func() (map[string]string, []avisoLeida) {
	fijos := map[string]string{}
	var con []registroFrase
	propio := func(es string) int { return len(avisoMarca.ReplaceAllString(es, "")) }
	for _, p := range idioma.Pares() {
		if es := p[1]; !strings.Contains(es, "%") {
			if _, ya := fijos[es]; !ya {
				fijos[es] = p[0]
			}
		} else if propio(es) >= registroMinimo {
			con = append(con, registroFrase(p))
		}
	}
	slices.SortStableFunc(con, func(a, b registroFrase) int { return cmp.Compare(propio(b[1]), propio(a[1])) })
	formas := make([]avisoLeida, len(con))
	for i, f := range con {
		formas[i] = avisoLeer(f, idioma.ES)
	}
	return fijos, formas
})

// apiUna es una frase sola, del catálogo de la API o de lo declarado.
func apiUna(s string) (string, bool) {
	if out, ok := apiFijos()[s]; ok {
		return out, true
	}
	fijos, declaradas := registro()
	if out, ok := fijos[s]; ok {
		return out, true
	}
	for _, formas := range [][]avisoLeida{apiFormas(), declaradas} {
		for _, f := range formas {
			if m := f.entera.FindStringSubmatch(s); m != nil {
				return f.escribir(formas, idioma.EN, m, 0), true
			}
		}
	}
	return "", false
}

// apiPorFrases traduce un mensaje armado con varias frases de sitios distintos: en cada paso, el tramo más largo que acabe
// en punto y se reconozca. Si una no se reconoce, no traduce ninguna.
func apiPorFrases(s string) (string, bool) {
	var b strings.Builder
	for rest := s; ; {
		found := false
		for end := len(rest); end > 0; end-- {
			if end < len(rest) && (rest[end] != ' ' && rest[end] != '\n' || rest[end-1] != '.' && rest[end-1] != '?') {
				continue
			}
			out, ok := apiUna(rest[:end])
			if !ok {
				continue
			}
			b.WriteString(out)
			if end == len(rest) {
				return b.String(), true
			}
			b.WriteByte(rest[end])
			rest, found = rest[end+1:], true
			break
		}
		if !found {
			return "", false
		}
	}
}
