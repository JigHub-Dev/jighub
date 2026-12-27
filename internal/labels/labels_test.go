package labels_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/review"
	"jighub/internal/store"
)

func TestLabelsAndReview(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	for tx := int64(1); tx <= 3; tx++ {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "robot", Motive: "m", Task: "t", Folder: "f",
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	cs := conv.New(pool, q)
	ls := labels.New(q, cs)
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	who := conv.User(ana.ID, "ana")

	eff, err := ls.Effective(ctx, proj)
	if err != nil || len(eff) != len(labels.Default) || !eff[0].Inherited {
		t.Fatalf("heredadas = %+v %v", eff, err)
	}
	// El proyecto tapa una heredada con una propia del mismo nombre.
	own, err := ls.Create(ctx, proj, false, labels.Input{Name: "Bug", Color: "#FF00AA", Description: "el nuestro"})
	if err != nil || own.Color != "ff00aa" {
		t.Fatalf("crear: %+v %v", own, err)
	}
	if _, err := ls.Create(ctx, proj, false, labels.Input{Name: "bug", Color: "000000"}); err != labels.ErrTaken {
		t.Fatalf("duplicada: %v", err)
	}
	if _, err := ls.Create(ctx, proj, false, labels.Input{Name: "a,b", Color: "000000"}); err != labels.ErrName {
		t.Fatalf("nombre: %v", err)
	}
	if _, err := ls.Create(ctx, proj, false, labels.Input{Name: "x", Color: "zzz"}); err != labels.ErrColor {
		t.Fatalf("color: %v", err)
	}
	eff, _ = ls.Effective(ctx, proj)
	bugs := 0
	for _, l := range eff {
		if l.Name == "bug" || l.Name == "Bug" {
			bugs++
			if l.Inherited {
				t.Fatal("la propia debe tapar a la heredada")
			}
		}
	}
	if bugs != 1 {
		t.Fatalf("bug aparece %d veces", bugs)
	}
	var mejora labels.Label
	for _, l := range eff {
		if l.Name == "mejora" {
			mejora = l
		}
	}
	sub := conv.Subject{Project: proj, Kind: "land", Key: "2"}
	if ok, err := ls.Apply(ctx, sub, own.ID, who); !ok || err != nil {
		t.Fatalf("aplicar: %v %v", ok, err)
	}
	if ok, _ := ls.Apply(ctx, sub, own.ID, who); ok {
		t.Fatal("aplicar dos veces no cambia nada")
	}
	_, _ = ls.Apply(ctx, sub, mejora.ID, who)
	_, _ = ls.Apply(ctx, conv.Subject{Project: proj, Kind: "land", Key: "3"}, mejora.ID, who)
	keys, unk, err := ls.Filter(ctx, proj, "land", []string{"bug", "mejora"})
	if err != nil || len(unk) != 0 || len(keys) != 1 || keys[0] != "2" {
		t.Fatalf("filtro y: %v %v %v", keys, unk, err)
	}
	keys, _, _ = ls.Filter(ctx, proj, "land", []string{"MEJORA"})
	if len(keys) != 2 {
		t.Fatalf("filtro mejora: %v", keys)
	}
	if _, unk, _ := ls.Filter(ctx, proj, "land", []string{"nada"}); len(unk) != 1 {
		t.Fatal("etiqueta desconocida")
	}
	got, _ := ls.ForSubjects(ctx, proj, "land", []string{"2", "3"})
	if len(got["2"]) != 2 || len(got["3"]) != 1 {
		t.Fatalf("por sujeto: %+v", got)
	}
	if ok, _ := ls.Remove(ctx, sub, own.ID, who); !ok {
		t.Fatal("quitar")
	}
	c, _ := cs.Load(ctx, sub, conv.Viewer{})
	if len(c.Entries) != 3 { // labeled bug, labeled mejora, unlabeled bug
		t.Fatalf("eventos de la línea de tiempo = %d", len(c.Entries))
	}

	// revisión
	rs := review.New(q, cs)
	if _, err := rs.Add(ctx, proj, "jighub", 2, who, "concern", ""); err != review.ErrNeedBody {
		t.Fatalf("reparo sin texto: %v", err)
	}
	if _, err := rs.Add(ctx, proj, "jighub", 99, who, "ok", ""); err != review.ErrNoLand {
		t.Fatalf("land inexistente: %v", err)
	}
	r, err := rs.Add(ctx, proj, "jighub", 2, who, "concern", "Falta manejar `nil` en @3")
	if err != nil {
		t.Fatal(err)
	}
	sum, _ := rs.Summaries(ctx, proj, []uint64{1, 2})
	if sum[2].State() != "con-reparos" || sum[1].State() != "sin-revisar" {
		t.Fatalf("resumen: %+v", sum)
	}
	if _, err := rs.Add(ctx, proj, "jighub", 2, who, "ok", ""); err != nil {
		t.Fatal(err)
	}
	if err := rs.Resolve(ctx, proj, "jighub", r.ID, who, "Arreglado en @3"); err != nil {
		t.Fatal(err)
	}
	if err := rs.Resolve(ctx, proj, "jighub", r.ID, who, ""); err != review.ErrNotOpen {
		t.Fatalf("resolver dos veces: %v", err)
	}
	sum, _ = rs.Summaries(ctx, proj, []uint64{2})
	if sum[2].State() != "revisado" || sum[2].Resolved != 1 {
		t.Fatalf("tras resolver: %+v", sum)
	}
	items, _ := rs.List(ctx, proj, 2)
	if len(items) != 2 || items[0].Open || items[0].ResolvedBy != "ana" {
		t.Fatalf("lista: %+v", items)
	}
	notes := dbtest.AvisosDeAgente(t, pool, p.ID, "robot")
	if len(notes) != 1 || notes[0].Kind != "review" {
		t.Fatalf("aviso al agente autor: %+v", notes)
	}
}

func TestParseQuery(t *testing.T) {
	q := labels.ParseQuery(`etiqueta:bug etiqueta:"buen primer cambio" agente:robot arreglo   parser`)
	if len(q.Labels) != 2 || q.Labels[1] != "buen primer cambio" || q.Agent != "robot" || q.Text != "arreglo parser" {
		t.Fatalf("%+v", q)
	}
	if q.String() != `etiqueta:bug etiqueta:"buen primer cambio" agente:robot arreglo parser` {
		t.Fatal(q.String())
	}
}

// El juego de una organización que se quedó a medias (la marca puesta y solo las primeras) se completa al usarlo; el que
// alguien borró después no vuelve.
func TestJuegoAMediasSeCompleta(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	ls := labels.New(q, conv.New(pool, q))
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	cuantas := func() (n int) {
		t.Helper()
		if err := ls.SeedOrg(ctx, org.ID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM labels WHERE org_id = $1 AND project_id IS NULL`, org.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	todas := cuantas()
	exec(`DELETE FROM labels WHERE org_id = $1 AND name <> $2`, org.ID, labels.Default[0].Name)
	// Una siembra cortada escribía la marca antes que las etiquetas, no en la misma sentencia.
	exec(`UPDATE labels_seeded SET seeded_at = seeded_at - interval '1 second' WHERE org_id = $1`, org.ID)
	if n := cuantas(); n != todas {
		t.Fatalf("a medias: %d de %d", n, todas)
	}
	// Completado una vez: borrarlas después se respeta.
	exec(`DELETE FROM labels WHERE org_id = $1 AND name <> $2`, org.ID, labels.Default[0].Name)
	if n := cuantas(); n != 1 {
		t.Fatalf("lo borrado a propósito volvió: %d", n)
	}
}
