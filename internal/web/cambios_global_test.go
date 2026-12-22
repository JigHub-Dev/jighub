package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// `/buscar/cambios` solo mira y solo cuenta lo que quien busca puede leer.
func TestBuscarCambiosEntreProyectos(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	seed := func(x store.CreateProjectParams, motive string) {
		p, err := e.q.CreateProject(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "ana", Motive: motive,
			Folder: "f", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
	}
	seed(store.CreateProjectParams{OrgID: equipo.ID, Slug: "alfa", Name: "Alfa", JigdProject: "alfa", Visibility: "private"}, "Quita el zzbuscado viejo")
	seed(store.CreateProjectParams{OrgID: ajena.ID, Slug: "zzoculto", Name: "Zzoculto", JigdProject: "zzoculto", Visibility: "private"}, "El zzbuscado secreto")

	b := expect(t, e.get(t, "/buscar/cambios?q=zzbuscado"), 200, "Quita el zzbuscado viejo", "equipo/alfa", `href="/equipo/alfa/cambio/1"`,
		`href="/equipo/alfa/tronco?q=zzbuscado"`)
	notContain(t, "privado ajeno", b, "secreto", "zzoculto", "zzajena")
	// Pedirlo por su nombre responde igual que pedir uno que no existe.
	for _, q := range []string{"zzbuscado+org:zzajena", "zzbuscado+proyecto:zzajena/zzoculto", "zzbuscado+proyecto:zzajena/noexiste"} {
		b = expect(t, e.get(t, "/buscar/cambios?q="+q), 200, "No hay proyectos donde buscar", "Se buscó en 0 proyectos")
		notContain(t, "ajeno por nombre", b, "secreto")
	}
	expect(t, e.get(t, "/buscar/cambios?q=antes:@3"), 200, "antes: solo vale con proyecto:")
	expect(t, e.get(t, "/buscar/cambios"), 200, "Buscar cambios")
	expect(t, e.get(t, "/buscar?q=zzbuscado"), 200, `href="/buscar/cambios?q=zzbuscado"`)

	e.cookie = nil // sin sesión no se busca
	notContain(t, "sin sesión", body(e.get(t, "/buscar/cambios?q=zzbuscado")), "zzbuscado viejo")
}

// El Tronco filtra por las palabras del motivo, que antes no miraba.
func TestTroncoFiltraPorMotivo(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	expect(t, e.get(t, "/equipo/jig/tronco?q=zznada"), 200, "No hay cambios que mostrar")
	notContain(t, "coincide", body(e.get(t, "/equipo/jig/tronco?q=cambia")), "No hay cambios que mostrar")
	expect(t, e.get(t, "/equipo/jig/tronco?q=desde:ayer"), 200, "quiere una fecha")
}
