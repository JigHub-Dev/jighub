package espacio_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/espacio"
)

// Un proyecto en duda no se pregunta a jig (el cliente lo rechaza): no puede dejar sin medir al resto de lo de su dueño.
func TestProyectoEnDudaNoDejaSinMedirAlDueno(t *testing.T) {
	e := newEnv(t, 8)
	ctx := context.Background()
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	bien, dudoso := e.project(org, "bien"), e.project(org, "dudoso")
	e.jig.bytes[bien.JigdProject], e.jig.bytes[dudoso.JigdProject] = mb, 3*mb
	e.exec("UPDATE projects SET jigd_doubt_ms = 1 WHERE id = $1", dudoso.ID)
	st := e.balance(espacio.Person(ana.ID))
	if len(st.Projects) != 1 || st.Projects[0].ID != bien.ID || st.Used() != mb {
		t.Fatalf("medido: %+v, usa %d", st.Projects, st.Used())
	}
	if _, set := e.jig.quota[dudoso.JigdProject]; set {
		t.Error("se le puso tope a un proyecto en duda")
	}
	if _, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil); errors.Is(err, espacio.ErrUnmeasured) {
		t.Error(err)
	}
}
