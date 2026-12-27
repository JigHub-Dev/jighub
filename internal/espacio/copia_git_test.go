package espacio_test

import (
	"context"
	"testing"

	"jighub/internal/espacio"
)

// jig cuenta contra el tope la copia para `git clone`. Si jighub repartiera solo por los contenidos, el proyecto recibiría un tope
// menor que lo que jig ya cuenta como ocupado y no entraría nada.
func TestLaCopiaDeGitCuentaAlRepartir(t *testing.T) {
	const tope = 1000 * mb
	e := newEnv(t, 1000)
	ana := e.person("ana")
	o := e.org("casa", "gratis", ana)
	a, b := e.project(o, "a"), e.project(o, "b")
	e.jig.bytes[a.JigdProject], e.jig.bytes[b.JigdProject] = 166*mb, 100*mb
	e.jig.mirrors = map[string]int64{a.JigdProject: 479 * mb}
	ctx := context.Background()

	st, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Used(); got != 745*mb {
		t.Fatalf("ocupado %d MB", got/mb)
	}
	if _, quotas := e.jig.total(a.JigdProject, b.JigdProject); quotas > tope {
		t.Fatalf("los topes suman %d MB", quotas/mb)
	}
	if !e.jig.land(a.JigdProject, mb) {
		t.Fatalf("no entra un cambio: tope %d MB", e.jig.quota[a.JigdProject]/mb)
	}

	d, err := e.svc.Breakdown(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]int64{}
	for _, p := range d.Parts {
		parts[p.Key] = p.Bytes
	}
	if parts[espacio.PartCode] != 167*mb || parts[espacio.PartGitCopy] != 479*mb || d.Total != 646*mb {
		t.Fatalf("desglose: %v, total %d", parts, d.Total)
	}
}

// Con el dueño pasado de su tope, el de cada proyecto no baja de lo que jig ya cuenta: no crece, pero tampoco se rechaza lo que
// no suma nada.
func TestElTopeNoQuedaPorDebajoDeLoQueJigCuenta(t *testing.T) {
	e := newEnv(t, 600)
	ana := e.person("ana")
	o := e.org("casa", "gratis", ana)
	a := e.project(o, "a")
	e.jig.bytes[a.JigdProject] = 166 * mb
	e.jig.mirrors = map[string]int64{a.JigdProject: 479 * mb}
	e.jig.quota[a.JigdProject] = 400 * mb // puesto cuando no se contaba la copia
	if _, err := e.svc.Balance(context.Background(), espacio.Person(ana.ID), 0, nil); err != nil {
		t.Fatal(err)
	}
	if q := e.jig.quota[a.JigdProject]; q != 645*mb {
		t.Fatalf("tope %d MB", q/mb)
	}
	if e.jig.land(a.JigdProject, mb) {
		t.Fatal("entra un cambio con el dueño pasado de su tope")
	}
}
