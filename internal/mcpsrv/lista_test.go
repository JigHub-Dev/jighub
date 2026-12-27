package mcpsrv

import (
	"encoding/json"
	"testing"
)

// La lista se prepara una vez por filtro (lista.go): la guardada es la misma que la primera, y la de un filtro no vale para otro.
func TestListaGuardadaPorFiltro(t *testing.T) {
	ts := filterServer(t)
	queries := []string{"", "?readonly=1", "?toolsets=wiki", "?toolsets=wiki&readonly=1"}
	first, count := map[string]string{}, map[string]int{}
	for pass := range 2 {
		for _, q := range queries {
			tools := toolNames(t, filteredClient(t, ts, q))
			b, err := json.Marshal(tools)
			if err != nil {
				t.Fatal(err)
			}
			if pass == 0 {
				first[q], count[q] = string(b), len(tools)
			} else if first[q] != string(b) {
				t.Errorf("%q: la lista guardada no es la primera (%d herramientas, antes %d)", q, len(tools), count[q])
			}
		}
	}
	for _, narrower := range [][2]string{{"", "?readonly=1"}, {"", "?toolsets=wiki"}, {"?toolsets=wiki", "?toolsets=wiki&readonly=1"}} {
		if count[narrower[0]] <= count[narrower[1]] {
			t.Errorf("%q anuncia %d herramientas y %q, %d", narrower[1], count[narrower[1]], narrower[0], count[narrower[0]])
		}
	}
}
