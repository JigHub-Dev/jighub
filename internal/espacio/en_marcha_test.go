package espacio_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/espacio"
)

// Una subida de historia va directa a jigd: CheckUploads la ve en `usage.upload_bytes` y le da el hueco del dueño, sin pasarlo.
func TestSubidaEnMarchaRecibeElHueco(t *testing.T) {
	const tope, holgura = 1000 * mb, 256 << 10
	e := newEnv(t, 1000)
	e.svc.SmallRoom = holgura
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.jig.uploads = map[string]int64{}
	ana := e.person("ana")
	o := e.org("casa", "gratis", ana)
	a, b, c := e.project(o, "a"), e.project(o, "b"), e.project(o, "c")
	names := []string{a.JigdProject, b.JigdProject, c.JigdProject}
	ctx := context.Background()
	if _, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil); err != nil {
		t.Fatal(err)
	}
	mira := func(paso string) (qa, qb, qc int64) {
		t.Helper()
		if err := e.svc.CheckUploads(ctx); err != nil {
			t.Fatal(err)
		}
		if _, quotas := e.jig.total(names...); quotas > tope {
			t.Fatalf("%s: los topes suman %d y el dueño tiene %d", paso, quotas, int64(tope))
		}
		return e.jig.quota[a.JigdProject], e.jig.quota[b.JigdProject], e.jig.quota[c.JigdProject]
	}
	reparto := func(paso string) {
		t.Helper()
		if qa, qb, qc := mira(paso); qa > tope/2 || qb < tope/4 || qc < tope/4 {
			t.Fatalf("%s: no volvió al reparto normal: %d %d %d", paso, qa, qb, qc)
		}
	}
	reparto("sin subidas")

	e.jig.uploads[a.JigdProject] = mb
	if qa, qb, _ := mira("sube a"); qa != tope-2*holgura || qb != holgura {
		t.Fatalf("sube a: %d %d", qa, qb)
	}
	e.jig.uploads[b.JigdProject] = mb
	if qa, qb, qc := mira("suben a y b"); qa < tope*4/10 || qb < tope*4/10 || qc != holgura {
		t.Fatalf("suben a y b: %d %d %d", qa, qb, qc)
	}
	clear(e.jig.uploads)
	reparto("terminan")

	// Abandonada: lo que espera sigue en jig un día, pero deja de contar.
	e.jig.uploads[a.JigdProject] = 2 * mb
	if qa, _, _ := mira("sube a otra vez"); qa < tope*9/10 {
		t.Fatalf("sube a otra vez: %d", qa)
	}
	now = now.Add(31 * time.Minute)
	reparto("abandonada")
	clear(e.jig.uploads)

	// Al empaquetar encoge sin mover el tronco: lo anotado se corrige.
	anotado := func() (n int64) {
		if err := e.pool.QueryRow(ctx, "SELECT bytes FROM project_storage WHERE project_id = $1", a.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	e.jig.bytes[a.JigdProject] = 300 * mb
	if _, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil); err != nil {
		t.Fatal(err)
	}
	e.jig.bytes[a.JigdProject] = 30 * mb
	mira("empaquetado")
	if n := anotado(); n != 30*mb {
		t.Fatalf("anotado %d", n)
	}
}
