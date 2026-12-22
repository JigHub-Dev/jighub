package proposals_test

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// ocupado es un jig que solo sabe cuánto ocupa el proyecto.
type ocupado struct{ bytes int64 }

func (o *ocupado) Usage(_ context.Context, project string) (jigd.ProjectUsage, error) {
	return jigd.ProjectUsage{Project: project, Bytes: o.bytes}, nil
}

func (o *ocupado) SetProjectQuota(context.Context, string, int64) error { return nil }

// spaceFor es el tope de espacio de una instalación con capMB por dueño y freeMB de máximo exento.
func spaceFor(pool *pgxpool.Pool, jig *ocupado, capMB, freeMB int64) *espacio.Service {
	qs := quota.New(pool, false)
	qs.StorageBaseMB, qs.MergedFreeMB = capMB, freeMB
	return espacio.New(pool, jig, qs)
}

// ownedBy deja la organización como creada por esa persona: su espacio y el de sus proyectos son uno.
func ownedBy(t *testing.T, pool *pgxpool.Pool, org, user uuid.UUID) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, false)", org, user); err != nil {
		t.Fatal(err)
	}
}

// bin es un archivo binario de n bytes: ocupa lo suyo y su diff casi nada.
func bin(name string, n int) proposals.Input {
	return proposals.Input{Title: "Sube " + name, Files: []proposals.FileInput{{Path: name, Content: append([]byte{0}, bytes.Repeat([]byte{'x'}, n-1)...)}}}
}

// Ataque: unir en bucle en un proyecto propio. Hasta el máximo exento el espacio cobrado solo sube por los diffs; pasado, cada
// vuelta vuelve a contar entera.
func TestUnirEnBucleCuentaPasadoElMaximo(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	ownedBy(t, pool, p.OrgID, ana.ID)
	const size, free = 400 << 10, 1 << 20
	space := spaceFor(pool, &ocupado{}, 100, 1)
	var before, merged int64
	for i := range 5 {
		pr, err := svc.Create(ctx, p, ana, bin("f"+strconv.Itoa(i)+".bin", size))
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
			t.Fatal(err)
		}
		content, rest := inRevision(t, pool, pr.ID, pr.Rev)
		st, err := space.Balance(ctx, espacio.Person(ana.ID), 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		merged += content
		exempt := min(merged, free)
		if st.Other.Merged != merged || st.Other.Exempt != exempt || st.ExemptMax != free {
			t.Fatalf("vuelta %d: unido %d exento %d máximo %d", i, st.Other.Merged, st.Other.Exempt, st.ExemptMax)
		}
		grew := st.Other.Proposals - before
		want := content + rest + int64(len("Primera versión")) - (exempt - min(merged-content, free))
		if grew != want {
			t.Fatalf("vuelta %d: creció %d, quería %d", i, grew, want)
		}
		if i < 2 && grew >= size || i > 2 && grew < size {
			t.Fatalf("vuelta %d: creció %d", i, grew)
		}
		before = st.Other.Proposals
	}
}

// Con el dueño lleno (o sin sitio para lo que entra) «Unir» se rechaza con el aviso de siempre y sin mandar nada a jig. Si quien
// paga la propuesta es el mismo dueño, lo que deja de contar hace el hueco.
func TestUnirSinSitioSeRechazaAntesDeJig(t *testing.T) {
	const mb, size = 1 << 20, 400 << 10
	for name, c := range map[string]struct {
		own       bool
		free, jig int64 // máximo exento en MB y lo que ocupa el proyecto
		enters    bool
	}{
		"en el tope":                   {own: false, free: 1, jig: mb, enters: false},
		"propio y en el tope":          {own: true, free: 1, jig: mb, enters: false},
		"ajeno sin sitio":              {own: false, free: 1, jig: mb - 100<<10, enters: false},
		"ajeno con sitio":              {own: false, free: 1, jig: mb - 500<<10, enters: true},
		"propio: lo exento hace hueco": {own: true, free: 1, jig: mb - size - 100<<10, enters: true},
		"propio sin máximo exento":     {own: true, free: 0, jig: mb - size - 100<<10, enters: false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
			setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
			if c.own {
				ownedBy(t, pool, p.OrgID, ana.ID)
			}
			jig := &ocupado{}
			space := spaceFor(pool, jig, 1, c.free)
			svc.Space = space
			svc.Explain = func(ctx context.Context, org, viewer uuid.UUID) string { return space.Explain(ctx, org, viewer, 0) }
			pr, err := svc.Create(ctx, p, ana, bin("g.bin", size))
			if err != nil {
				t.Fatal(err)
			}
			svc.Wait()
			jig.bytes = c.jig
			sent := len(fj.lands)
			res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev)
			got, gerr := svc.Get(ctx, p, pr.Number)
			if gerr != nil {
				t.Fatal(gerr)
			}
			if c.enters {
				if err != nil || got.State != proposals.StateMerged || got.MergedTx != res.Tx {
					t.Fatalf("tenía que entrar: %v %s", err, got.State)
				}
				return
			}
			if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "No entró. No queda espacio") {
				t.Fatalf("tenía que rechazarse con el aviso: %v", err)
			}
			if len(fj.lands) != sent || got.State != proposals.StateOpen {
				t.Fatalf("no se manda nada a jig ni se toca la propuesta: %d lands, %s", len(fj.lands)-sent, got.State)
			}
		})
	}
}

// Con la versión ya en su tronco corto jig la cuenta: solo hace falta no estar en el tope, y en el tope no se injerta nada.
func TestUnirEnElTopeNoInjerta(t *testing.T) {
	e := newTrunkEnv(t)
	jig := &ocupado{}
	e.svc.Space = spaceFor(e.pool, jig, 1, 1)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/a.md", Content: []byte(strings.Repeat("a\n", 100<<10))})
	version := revOf(e.ctx, e.svc, e.p, pr.Number)
	lands, grafts := len(e.tj.lands), len(e.tj.grafts)
	jig.bytes = 1 << 20
	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, version); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "No queda espacio") {
		t.Fatalf("en el tope no se une: %v", err)
	}
	if len(e.tj.lands) != lands || len(e.tj.grafts) != grafts {
		t.Fatalf("no se manda nada a jig: %d lands, %d injertos", len(e.tj.lands)-lands, len(e.tj.grafts)-grafts)
	}
	jig.bytes = 1<<20 - 100<<10 // cabe justo porque el tronco ya la tiene
	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, version); err != nil {
		t.Fatalf("con la copia ya contada tiene que entrar: %v", err)
	}
	if len(e.tj.grafts) != grafts+1 {
		t.Fatalf("entra por el injerto: %d", len(e.tj.grafts)-grafts)
	}
}

// Borrar la cuenta que pagaba: de lo unido queda, a cuenta de la organización, el diff de todo lo que entró, también el de los
// archivos que eran copia sin cobrar de una versión anterior.
func TestBajaCobraALaOrganizacionLasCopiasDeLoUnido(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, big("extra"))
	if err != nil {
		t.Fatal(err)
	}
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main // otro\n", "lib/util.go": "package lib\n"})
	if pr, err = svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	var reused int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM proposal_changes WHERE reused").Scan(&reused); err != nil || reused == 0 {
		t.Fatalf("la prueba necesita copias sin cobrar: %d %v", reused, err)
	}
	_, rest := inRevision(t, pool, pr.ID, pr.Rev)
	q, all := store.New(pool), rls.Maintenance(ctx, "prueba")
	if err := q.BajaPropuestas(all, []uuid.UUID{ana.ID}); err != nil {
		t.Fatal(err)
	}
	sum, err := q.SumStoredFileBytes(all, store.SumStoredFileBytesParams{OrgIds: []uuid.UUID{p.OrgID}})
	if err != nil {
		t.Fatal(err)
	}
	if want := rest + notes(t, pool); sum.Proposals != want || sum.Merged != 0 {
		t.Fatalf("a cuenta de la organización: %d (quería %d), unido %d", sum.Proposals, want, sum.Merged)
	}
	if got := proposalBytes(t, pool, ana.ID); got != 0 {
		t.Fatalf("la cuenta borrada no paga nada: %d", got)
	}
}
