package conv_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

func readsNothing(context.Context, uuid.UUID) bool { return false }

// backs son las citas que quien mira (ctx) ve en la página de sub, y si queda algún hueco «hay más».
func (e env) backs(t *testing.T, ctx context.Context, sub conv.Subject) (n int, more bool) {
	t.Helper()
	cv, err := e.svc.LoadPage(ctx, sub, conv.Viewer{}, conv.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range cv.Entries {
		if en.Back != nil {
			n++
		}
		more = more || en.More != nil
	}
	return n, more
}

func (e env) acuario(t *testing.T, key string) conv.Subject {
	t.Helper()
	return conv.Subject{Project: conv.Project{ID: e.other(t), OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: "acuario"}, Kind: "land", Key: key}
}

// Las citas de un proyecto que quien mira no lee no dejan ni hueco ni «hay más», por muchas que sean.
func TestCitasIlegiblesNoCuentanEnLaPaginacion(t *testing.T) {
	e := setup(t)
	all, none := conv.WithReadable(context.Background(), readsAll), conv.WithReadable(context.Background(), readsNothing)
	target := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	for i := range 40 {
		if err := e.q.InsertRef(all, store.InsertRefParams{ProjectID: e.other(t), SourceKind: "land", SourceKey: strconv.Itoa(i + 1),
			TargetProjectID: e.proj.ID, TargetKind: "land", TargetKey: "3"}); err != nil {
			t.Fatal(err)
		}
	}
	if n, more := e.backs(t, none, target); n != 0 || more {
		t.Fatalf("sin lectura: %d citas, hueco %v", n, more)
	}
	if n, more := e.backs(t, all, target); n == 0 || !more {
		t.Fatalf("con lectura: %d citas, hueco %v", n, more)
	}
}

// Quien no lee el proyecto citado no deja cita en él, y quien edita sin leerlo no quita la que ya estaba.
func TestCitaPideLeerElDestino(t *testing.T) {
	e := setup(t)
	all, none := conv.WithReadable(context.Background(), readsAll), conv.WithReadable(context.Background(), readsNothing)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.AddComment(none, sub, ana, conv.CommentInput{Body: "mira acuario@2"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.backs(t, all, e.acuario(t, "2")); n != 0 {
		t.Fatalf("quien no lee el destino no lo cita: %d", n)
	}
	c, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira acuario@1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditComment(none, c.ID, ana, "mira acuario@1, corregido"); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.backs(t, all, e.acuario(t, "1")); n != 1 {
		t.Fatalf("editar no pierde la cita: %d", n)
	}
}

// Un comentario oculto no muestra su cita.
func TestCitaDeTextoOculto(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(all, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "compra en acuario@2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.HideComment(all, c.ID, ana, "spam"); err != nil {
		t.Fatal(err)
	}
	target := e.acuario(t, "2")
	if n, _ := e.backs(t, all, target); n != 0 {
		t.Fatalf("oculto: %d citas en la página", n)
	}
	cv, err := e.svc.Load(all, target, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Entries) != 0 {
		t.Fatalf("oculto: %+v", cv.Entries)
	}
}

// Desde un proyecto no se llena de citas el asunto de otro: a partir del tope el texto entra sin citar.
func TestTopeDeCitasPorHora(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	for range 25 {
		if _, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "otra vez acuario@2"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := e.q.ListRefsTo(all, store.ListRefsToParams{TargetProjectID: e.other(t), TargetKind: "land", TargetKey: "2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 20 {
		t.Fatalf("citas guardadas: %d", len(rows))
	}
}

// La cita escrita en una descripción no se presenta como hecha «en un comentario»: la página la distingue.
func TestCitaDiceSiVieneDeUnaDescripcion(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	if err := e.svc.SetDescription(all, sub, ana, "arregla acuario@1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira acuario@2"}); err != nil {
		t.Fatal(err)
	}
	for key, description := range map[string]bool{"1": true, "2": false} {
		cv, err := e.svc.LoadPage(all, e.acuario(t, key), conv.Viewer{}, conv.PageRequest{})
		if err != nil {
			t.Fatal(err)
		}
		whole, err := e.svc.Load(all, e.acuario(t, key), conv.Viewer{})
		if err != nil {
			t.Fatal(err)
		}
		for _, entries := range [][]conv.Entry{cv.Entries, whole.Entries} {
			if len(entries) != 1 || entries[0].Back == nil || entries[0].Back.InDescription != description || !entries[0].Back.FromComment {
				t.Fatalf("cita en acuario@%s: %+v", key, entries)
			}
		}
	}
}

// `otra-org/proyecto@N` cita entre organizaciones: se ve al otro lado, con la organización en el nombre, y solo si se lee.
func TestCitaEntreOrganizaciones(t *testing.T) {
	e := setup(t)
	bg := context.Background()
	all, none := conv.WithReadable(bg, readsAll), conv.WithReadable(bg, readsNothing)
	org, err := e.q.UpsertOrg(bg, store.UpsertOrgParams{Slug: "lejana", Name: "Lejana"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.EnsureProject(bg, store.EnsureProjectParams{OrgID: org.ID, Slug: "faro", Name: "faro", JigdProject: "faro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertTrunkRecord(bg, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "robot", Motive: "motivo", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	target := conv.Subject{Project: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "lejana", Slug: "faro"}, Kind: "land", Key: "1"}
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira lejana/faro@1"}); err != nil {
		t.Fatal(err)
	}
	cv, err := e.svc.Load(all, target, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Entries) != 1 || cv.Entries[0].Back == nil || cv.Entries[0].Back.Href != "/equipo/jighub/cambio/3" || !strings.HasPrefix(cv.Entries[0].Back.Label, "equipo/jighub") {
		t.Fatalf("citado desde otra organización: %+v", cv.Entries)
	}
	if n, more := e.backs(t, none, target); n != 0 || more {
		t.Fatalf("sin lectura: %d citas, hueco %v", n, more)
	}
	// El motivo de un cambio no deja cita en un proyecto privado de otra organización: no consta quién lo escribió.
	if err := e.svc.SyncSourceRefs(all, conv.Subject{Project: e.proj, Kind: "land", Key: "4"}, "como en lejana/faro@1"); err != nil {
		t.Fatal(err)
	}
	if list, err := e.svc.CitedBy(all, target); err != nil || len(list) != 1 {
		t.Fatalf("citas: %d %v", len(list), err)
	}
}

// Volver a leer el motivo de un cambio no repite el aviso de una cita ni la renueva en los topes; la que ya no está se quita.
func TestMotivoReleidoNoRepiteLasCitas(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	var cited []string
	e.svc.SetHook(func(_ context.Context, o conv.Occurrence) {
		if o.Kind == "cited" {
			cited = append(cited, o.Data["target_key"].(string))
		}
	})
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	sync := func(text string) {
		t.Helper()
		if err := e.svc.SyncSourceRefs(all, sub, text); err != nil {
			t.Fatal(err)
		}
	}
	sync("como en acuario@1")
	old := time.Now().Add(-2 * time.Hour)
	if _, err := e.pool.Exec(all, "UPDATE conv_refs SET created_at = $1", old); err != nil {
		t.Fatal(err)
	}
	sync("como en acuario@1")
	var at time.Time
	if err := e.pool.QueryRow(all, "SELECT created_at FROM conv_refs").Scan(&at); err != nil {
		t.Fatal(err)
	}
	if len(cited) != 1 || at.Sub(old).Abs() > time.Second {
		t.Fatalf("releer: avisos %v, cita de %v", cited, at)
	}
	sync("como en acuario@2")
	before, _ := e.backs(t, all, e.acuario(t, "1"))
	now, _ := e.backs(t, all, e.acuario(t, "2"))
	if before != 0 || now != 1 || len(cited) != 2 || cited[1] != "2" {
		t.Fatalf("cambiar: quedan %d y %d, avisos %v", before, now, cited)
	}
}
