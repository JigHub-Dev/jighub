package intentos_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/fuentes"
	"jighub/internal/intentos"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

type verifier struct{ held []jigd.Held }

func (v verifier) VerifyFull(context.Context, string) (jigd.VerifyFull, error) {
	return jigd.VerifyFull{Held: v.held}, nil
}

func TestIntentos(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	must(err)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	must(err)
	must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}))
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"})
	must(err)

	start := time.Now().Add(-48 * time.Hour)
	at := func(tx int64) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: start.Add(time.Duration(tx) * time.Minute), Valid: true}
	}
	secret := "ghp_" + strings.Repeat("a1B2c3D4", 5)[:36]
	change := func(tx int64, kind string, of int64, motive string, paths ...string) {
		t.Helper()
		var ofTx *int64
		if of != 0 {
			ofTx = &of
		}
		must(q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: ofTx,
			Agent: "bot", Motive: motive, Files: int32(len(paths)), LandedAt: at(tx)}))
		touches := make([]string, len(paths))
		for i, path := range paths {
			touches[i] = `{"path":"` + path + `","op":"modify","size":1}`
		}
		must(q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: []byte("[" + strings.Join(touches, ",") + "]")}))
	}
	change(10, "land", 0, "cache de autoría", "z.go", "a.go")
	_, err = pool.Exec(ctx, `UPDATE trunk_index SET task = 'que abrir archivos grandes no tarde' WHERE project_id = $1 AND tx = 10`, p.ID)
	must(err)
	change(11, "revert", 10, "enseñaba líneas de otra versión "+secret, "z.go", "a.go")
	change(12, "land", 0, "cache por versión", "a.go")
	change(13, "land", 0, "otra cosa", "b.go")
	// Revertido y vuelto a meter deshaciendo la reversión: está dentro, no es un intento fallido.
	change(14, "land", 0, "recuperado", "c.go")
	change(15, "revert", 14, "por error", "c.go")
	change(16, "revert", 15, "vuelve", "c.go")
	change(17, "land", 0, "señalado por las pruebas", "b.go")

	number := int32(1)
	pr, err := q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: number, Title: "autoría en memoria", Trunk: "principal", BaseTx: 9,
		AuthorKind: "user", AuthorID: &ana.ID, AuthorName: "ana"})
	must(err)
	rev, err := q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: pr.ID, Rev: 1, BaseTx: 9, ByName: "ana", Files: 1})
	must(err)
	must(q.InsertProposalChange(ctx, store.InsertProposalChangeParams{RevisionID: rev.ID, Path: "a.go", Op: "modify"}))
	reason, by := "superseded", "ana"
	_, err = q.CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: number, ClosedBy: &by, CloseReason: &reason})
	must(err)

	source := intentos.Fuente{Q: tapado.Lecturas(q), Authz: authz.New(q), JD: verifier{[]jigd.Held{{Tx: 17, Agent: "bot", Said: []string{"falla TestX"}, TimeMs: at(17).Time.UnixMilli()}}}}
	viewer := authz.Actor{ID: ana.ID, Kind: "person", Handle: "ana"}
	ask := func(as authz.Actor, c fuentes.ConsultaIntentos) []fuentes.Intento {
		t.Helper()
		c.Project, c.Viewer = p, as
		got, err := source.En(ctx, c)
		must(err)
		return got
	}
	refs := func(list []fuentes.Intento) string {
		out := make([]string, len(list))
		for i, it := range list {
			out[i] = it.Clase + " " + it.Ref
		}
		return strings.Join(out, ", ")
	}

	all := ask(viewer, fuentes.ConsultaIntentos{})
	if got := refs(all); got != "rechazado #1, retenido @17, revertido @10" {
		t.Fatalf("todo el proyecto: %s", got)
	}
	reverted := all[2]
	// Quien es miembro la lee: si no, lo de abajo sobre taparla no probaría nada.
	if !strings.Contains(reverted.Motivo, secret) {
		t.Errorf("el miembro ve el motivo entero: %q", reverted.Motivo)
	}
	if reverted.URL != "/acme/cerrado/cambio/10" || !strings.Contains(reverted.Motivo, "@11") || !strings.Contains(reverted.Motivo, "@12") || strings.Contains(reverted.Motivo, "@13") {
		t.Errorf("el revertido dice quién lo deshizo y solo lo que entró después en sus archivos: %q en %s", reverted.Motivo, reverted.URL)
	}

	onlyA := ask(viewer, fuentes.ConsultaIntentos{Paths: []string{"a.go"}})
	if got := refs(onlyA); got != "rechazado #1, revertido @10" {
		t.Fatalf("por archivo: %s", got)
	}
	if first := onlyA[1].Paths[0]; first != "a.go" {
		t.Errorf("el archivo preguntado va primero: %s", first)
	}
	if got := refs(ask(viewer, fuentes.ConsultaIntentos{Paths: []string{"b.go"}})); got != "retenido @17" {
		t.Errorf("lo señalado sale por su archivo: %s", got)
	}
	if got := refs(ask(viewer, fuentes.ConsultaIntentos{Tema: "LÍNEAS versión"})); got != "revertido @10" {
		t.Errorf("por tema: %s", got)
	}
	// La tarea cuenta aunque no se enseñe, y cada palabra tiene que estar.
	if got := refs(ask(viewer, fuentes.ConsultaIntentos{Tema: "Grandes autoría"})); got != "revertido @10" {
		t.Errorf("por palabras de la tarea y el motivo: %s", got)
	}
	if got := ask(viewer, fuentes.ConsultaIntentos{Tema: "grandes memoria"}); len(got) != 0 {
		t.Errorf("una palabra que no está deja fuera: %s", refs(got))
	}
	if got := ask(authz.Actor{ID: uuid.New(), Kind: "person", Handle: "fuera"}, fuentes.ConsultaIntentos{}); len(got) != 0 {
		t.Errorf("quien no lee el proyecto no recibe nada: %s", refs(got))
	}

	// A quien no es miembro se le tapan las claves del motivo.
	outside := tapado.ConFuera(ctx, func(context.Context, uuid.UUID) bool { return true })
	got, err := source.En(outside, fuentes.ConsultaIntentos{Project: p, Viewer: viewer, Paths: []string{"a.go"}})
	must(err)
	for _, it := range got {
		if strings.Contains(it.Motivo, secret) {
			t.Errorf("salió la clave: %q", it.Motivo)
		}
	}
	if len(got) != 2 {
		t.Errorf("tapado no es quitar: %s", refs(got))
	}
	// Con un Querier sin tapar, la búsqueda por tema tampoco dice si la clave está.
	raw := source
	raw.Q = q
	probe, err := raw.En(outside, fuentes.ConsultaIntentos{Project: p, Viewer: viewer, Tema: secret})
	must(err)
	if len(probe) != 0 {
		t.Errorf("buscando la clave no sale nada: %s", refs(probe))
	}
}
