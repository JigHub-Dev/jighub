package espacio_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"jighub/internal/espacio"
	"jighub/internal/jigd"
)

// jigPreguntado anota por qué proyectos se pregunta.
type jigPreguntado struct {
	*jigMemoria
	mu    sync.Mutex
	asked []string
}

func (j *jigPreguntado) Usage(ctx context.Context, p string) (jigd.ProjectUsage, error) {
	j.mu.Lock()
	j.asked = append(j.asked, p)
	j.mu.Unlock()
	return j.jigMemoria.Usage(ctx, p)
}

func (j *jigPreguntado) preguntados() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := slices.Compact(slices.Sorted(slices.Values(j.asked)))
	j.asked = nil
	return out
}

// Con jig avisando de las subidas solo se pregunta por la avisada, por la que sigue en marcha cada minuto y por todas cada media
// hora; si jig no avisa, por todas en cada mirada.
func TestConAvisosSoloSeMiraLaSubidaAvisada(t *testing.T) {
	jig := &jigPreguntado{jigMemoria: &jigMemoria{bytes: map[string]int64{}, quota: map[string]int64{}, changes: map[string]uint64{}, uploads: map[string]int64{}}}
	e := newEnvWith(t, 1000, jig)
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	ana := e.person("ana")
	o := e.org("casa", "gratis", ana)
	a, b := e.project(o, "a"), e.project(o, "b")
	ctx := context.Background()
	if _, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil); err != nil {
		t.Fatal(err)
	}
	mirada := e.svc.Miradas()
	mira := func(paso string, tells bool, want ...string) {
		t.Helper()
		jig.preguntados()
		if err := mirada(ctx, tells); err != nil {
			t.Fatal(err)
		}
		got := jig.preguntados()
		if slices.Sort(want); !slices.Equal(got, want) {
			t.Fatalf("%s: preguntó por %v, se esperaba %v", paso, got, want)
		}
	}
	mira("la primera", true, a.JigdProject, b.JigdProject)
	now = now.Add(10 * time.Second)
	mira("sin avisos", true)
	mira("un jig que no avisa", false, a.JigdProject, b.JigdProject)

	jig.uploads[a.JigdProject] = mb
	e.svc.Uploading(a.JigdProject)
	jig.preguntados()
	if err := mirada(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := jig.quota[a.JigdProject]; got < 900*mb {
		t.Fatalf("la subida avisada recibe el hueco: %d", got)
	}
	now = now.Add(10 * time.Second)
	mira("sigue subiendo", true)
	now = now.Add(time.Minute)
	mira("al minuto", true, a.JigdProject)

	jig.usageErr = jigd.ErrUnavailable
	e.svc.Uploading(b.JigdProject)
	mira("jig no contesta", true, a.JigdProject, b.JigdProject)
	jig.usageErr = nil
	mira("se repite sin otro aviso", true, a.JigdProject, b.JigdProject)

	clear(jig.uploads)
	e.svc.Uploading(a.JigdProject)
	if err := mirada(ctx, true); err != nil {
		t.Fatal(err)
	}
	if qa, qb := jig.quota[a.JigdProject], jig.quota[b.JigdProject]; qa > 600*mb || qb < 200*mb {
		t.Fatalf("terminada, se vuelve al reparto normal: %d %d", qa, qb)
	}
	now = now.Add(31 * time.Minute)
	mira("el repaso", true, a.JigdProject, b.JigdProject)
	e.svc.Uploading("")
	mira("se perdió el hilo", true, a.JigdProject, b.JigdProject)
}
