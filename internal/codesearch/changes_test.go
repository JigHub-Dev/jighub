package codesearch

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestParseChanges(t *testing.T) {
	f, err := ParseChanges(`Revisión "Caché de autoría" -WIP -"sin probar" agente:Ana -agent:beto tarea:índice tipo:reversión desde:2026-12-01 hasta:2026-12-03 antes:@40 fix: "--notes"`)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want []string }{
		"palabras":   {f.Words, []string{"revision", "cache de autoria", "fix:", "--notes"}},
		"excluidas":  {f.Not, []string{"wip", "sin probar"}},
		"tareas":     {f.Tasks, []string{"indice"}},
		"agentes":    {f.Agents, []string{"ana"}},
		"sin agente": {f.NotAgents, []string{"beto"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, se esperaba %q", name, c.got, c.want)
		}
	}
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	if f.Kind != "revert" || !f.Since.Equal(day(1)) || !f.Until.Equal(day(4)) || f.Before != 40 {
		t.Errorf("filtros: %+v", f)
	}
	if f, err := ParseChanges("   "); err != nil || f.Active() {
		t.Errorf("vacía: %+v %v", f, err)
	}
	for _, bad := range []string{"tipo:merge", "desde:ayer", "antes:@0", "-tarea:x", "a b c d e f g h i j k", "etiqueta:x", "-ruta:vendor"} {
		var q *QueryError
		if _, err := ParseChanges(bad); !errors.As(err, &q) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestParseChangesPersona(t *testing.T) {
	f, err := ParseChanges(`persona:Ana -persona:"Luis Gil" arreglo`)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Active() || len(f.People) != 1 || f.People[0] != "ana" || len(f.NotPeople) != 1 || f.NotPeople[0] != "luis gil" || len(f.Words) != 1 {
		t.Errorf("%+v", f)
	}
}
