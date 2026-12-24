package symbols_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// cuentaPaseos cuenta las consultas que recorren todas las rutas y las filas que devuelve la que solo mira lo nuevo.
type cuentaPaseos struct {
	store.Querier
	paseos, filas int
}

func (c *cuentaPaseos) SymbolMissingAt(ctx context.Context, a store.SymbolMissingAtParams) ([]store.SymbolMissingAtRow, error) {
	c.paseos++
	return c.Querier.SymbolMissingAt(ctx, a)
}

func (c *cuentaPaseos) SymbolCoverage(ctx context.Context, a store.SymbolCoverageParams) (store.SymbolCoverageRow, error) {
	c.paseos++
	return c.Querier.SymbolCoverage(ctx, a)
}

func (c *cuentaPaseos) SymbolChangedSince(ctx context.Context, a store.SymbolChangedSinceParams) ([]store.SymbolChangedSinceRow, error) {
	rows, err := c.Querier.SymbolChangedSince(ctx, a)
	c.filas += len(rows)
	return rows, err
}

// colaSimbolos monta un proyecto con esas versiones; avanzar lleva el índice de rutas un @N más adelante y run indexa como la cola.
func colaSimbolos(t *testing.T, versions ...map[string]string) (q *cuentaPaseos, avanzar func(), run func(tx uint64, max, done, left, paseos, filas int)) {
	t.Helper()
	ctx := context.Background()
	repo := fakejigd.Repo{Project: "jig"}
	for _, files := range versions {
		repo.Versions = append(repo.Versions, fakejigd.Version{Agent: "ana", Motive: "cambia", Task: "t", Files: files})
	}
	fj := fakejigd.New(t, repo)
	q = &cuentaPaseos{Querier: store.New(dbtest.Pool(t))}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.Refresh(ctx, q, fj.Client, p); err != nil {
		t.Fatal(err)
	}
	s := &symbols.Service{Q: q, JD: fj.Client}
	avanzar = func() {
		t.Helper()
		if _, _, err := index.RefreshPaths(ctx, q, fj.Client, p, 1); err != nil {
			t.Fatal(err)
		}
	}
	run = func(tx uint64, max, done, left, paseos, filas int) {
		t.Helper()
		q.paseos, q.filas = 0, 0
		n, rem, err := s.IndexPending(ctx, p, tx, max, time.Minute)
		if err != nil || n != done || rem != left || q.paseos != paseos || q.filas != filas {
			t.Fatalf("@%d: indexados %d, quedan %d, paseos %d, filas %d (%v); quería %d, %d, %d, %d", tx, n, rem, q.paseos, q.filas, err, done, left, paseos, filas)
		}
		if c, err := s.CoverageAt(ctx, p, tx); err != nil || c.Missing != left {
			t.Fatalf("@%d: faltan %d en la base (%v), quería %d", tx, c.Missing, err, left)
		}
	}
	return q, avanzar, run
}

// Completo el índice, un cambio de una línea y el repaso sin cambios no recorren todas las rutas, y lo que quedó a medias se retoma.
func TestIndexPendingMiraSoloLoNuevo(t *testing.T) {
	uno := map[string]string{"a.go": "package p\n\nfunc A() {}\n", "b.go": "package p\n\nfunc B() {}\n", "c.go": "package p\n\nfunc C() {}\n"}
	dos := maps.Clone(uno)
	dos["a.go"] = "package p\n\nfunc A2() {}\n"
	tres := maps.Clone(dos)
	tres["d.go"], tres["e.go"] = "package p\n\nfunc D() {}\n", "package p\n\nfunc E() {}\n"
	_, avanzar, run := colaSimbolos(t, uno, dos, tres)

	avanzar()
	run(1, 2, 2, 1, 2, 0)    // primera vez, a medias: nada queda apuntado
	run(1, 1000, 1, 0, 2, 0) // se completa mirando entero
	run(1, 1000, 0, 0, 0, 0) // en reposo

	avanzar()
	run(2, 1000, 1, 0, 0, 2) // una fila, preguntada antes y después de indexar

	avanzar()
	run(3, 1, 1, 1, 0, 4) // entra uno de los dos nuevos
	run(3, 1, 1, 0, 0, 4) // y el otro en la vuelta siguiente
	run(3, 1000, 0, 0, 0, 0)
}

// Con más archivos que el tope, borrar uno mete en él a otro que no se tocó: hay que mirar entero.
func TestIndexPendingConTope(t *testing.T) {
	symbols.SetLimits(2, 0)
	t.Cleanup(func() { symbols.SetLimits(0, 0) })
	uno := map[string]string{"a.go": "package p\n\nfunc A() {}\n", "b.go": "package p\n\nfunc B() {}\n", "c.go": "package p\n\nfunc C() {}\n"}
	dos := maps.Clone(uno)
	delete(dos, "a.go")
	_, avanzar, run := colaSimbolos(t, uno, dos)

	avanzar()
	run(1, 1000, 2, 0, 2, 0)
	avanzar()
	run(2, 1000, 1, 0, 2, 1) // c.go
}
