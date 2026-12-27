package codesearch

import (
	"slices"
	"strings"
)

// Filtros de otras plataformas (repo:, user:, in:…) que aquí se buscan como texto: sin avisar, el resultado es «nada» y quien
// busca no sabe por qué. Solo se dice cuando no sale nada, porque «clave:valor» también puede ser texto de verdad.

// HintKind es la búsqueda a la que se refiere la pista.
type HintKind int

const (
	HintCode HintKind = iota
	HintChanges
	HintTickets
)

var foreignFilters = [...]struct{ foreign, valid string }{
	HintCode: {"repo repository repositorio user owner in extension ext fork sort author autor label etiqueta state is type size branch rama file symbol simbolo",
		"org:, proyecto:organización/nombre, ruta:, archivo:, lenguaje:, agente: y contiene: (con - delante, lo contrario)"}, // idioma: no
	HintChanges: {"repo repository repositorio user owner in author autor sort is state file branch rama message motivo extension lenguaje",
		"org:, proyecto:organización/nombre, ruta:, agente:, persona:, tarea:, tipo:, desde:, hasta: y antes:@N (con proyecto:)"}, // idioma: no
	HintTickets: {"repo repository repositorio user owner in state branch head base review reviewed-by team language path file",
		"is:issue, is:propuesta, is:open, is:closed, is:unida, autor:, asignado:, etiqueta:, tipo:, org:, proyecto:organización/nombre, desde:, hasta: y orden:"}, // idioma: no
}

// ForeignFilterHint dice qué partes de la consulta parecen filtros que esa búsqueda no tiene, y cuáles valen; vacío si ninguna.
func ForeignFilterHint(kind HintKind, query string) string {
	f := foreignFilters[kind]
	known := strings.Fields(f.foreign)
	var found []string
	for rest := strings.TrimLeft(query, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
		tok, after := nextToken(rest)
		rest = after
		key, val, ok := strings.Cut(strings.TrimPrefix(tok, "-"), ":")
		key = strings.ToLower(key)
		// «std::vector» y «http://…» son texto corriente.
		if ok && val != "" && val[0] != ':' && val[0] != '/' && slices.Contains(known, key) && !slices.Contains(found, key+":") {
			found = append(found, key+":")
		}
	}
	if len(found) == 0 {
		return ""
	}
	return "Aquí no hay filtro " + strings.Join(found, " ni ") + " (se buscó como texto). Valen " + f.valid + "." // idioma: no
}
