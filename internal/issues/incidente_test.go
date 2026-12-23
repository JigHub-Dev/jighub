package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// El incidente va a la cola una vez, con prioridad alta, lo manda una persona y el issue se cierra al volver a verde.
func TestIncidenteALaCola(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	in := jigd.Incident{ID: 7, Green: 3, Suspects: []uint64{5}, Tests: []string{"pago::cobra```"}}
	task := issues.IncidentTaskOf(e.cp, in)

	robot := conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}
	if _, _, err := e.svc.QueueIncident(ctx, e.cp, robot, task); !errors.Is(err, issues.ErrQueuePerson) {
		t.Fatalf("un agente no mete nada en la cola: %v", err)
	}

	n, created, err := e.svc.QueueIncident(ctx, e.cp, ana, task)
	if err != nil || !created || n == 0 {
		t.Fatalf("mandar: #%d %v %v", n, created, err)
	}
	if again, created, err := e.svc.QueueIncident(ctx, e.cp, ana, task); err != nil || created || again != n {
		t.Fatalf("sin duplicar: #%d %v %v", again, created, err)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || items[0].Number != n || items[0].Priority != 1 {
		t.Fatalf("en la cola con prioridad alta: %v %+v", err, items)
	}

	// Sigue en rojo: no se cierra. Con el verificador apagado, tampoco.
	for _, v := range []jigd.VerifyFull{{Enabled: true, Incident: &in}, {}} {
		if err := e.svc.CloseGreenIncidents(ctx, e.cp, v); err != nil {
			t.Fatal(err)
		}
		if i, err := e.svc.Get(ctx, e.cp, n); err != nil || !i.Open() {
			t.Fatalf("cerrado antes de tiempo: %v %+v", err, i)
		}
	}
	if err := e.svc.CloseGreenIncidents(ctx, e.cp, jigd.VerifyFull{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, e.cp, n); err != nil || i.Open() {
		t.Fatalf("en verde se cierra: %v %+v", err, i)
	}
	if items, err := e.svc.Queue(ctx, e.cp); err != nil || len(items) != 0 {
		t.Fatalf("y sale de la cola: %v %+v", err, items)
	}

	// Reabierto a mano, la siguiente lectura no lo vuelve a cerrar.
	if err := e.svc.Reopen(ctx, e.cp, n, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CloseGreenIncidents(ctx, e.cp, jigd.VerifyFull{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, e.cp, n); err != nil || !i.Open() {
		t.Fatalf("lo reabierto se queda abierto: %v %+v", err, i)
	}
	// El nombre de una prueba no puede cerrar el bloque donde va como dato.
	var body string
	if err := e.pool.QueryRow(ctx, "SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue'", e.proj.ID).Scan(&body); err != nil || strings.Count(body, "```") != 2 {
		t.Fatalf("texto del issue: %v %q", err, body)
	}
}

// La nota de cierre pasa a las notas del proyecto una vez, firmada y recortada.
func TestNotaDeCierreDeIncidente(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	who := issues.SwarmWriter{User: e.ana.ID, Name: "ana", Owner: e.ana.ID}
	for k, c := range []struct {
		body string
		kept bool
	}{
		{"  \n ", false},
		{"Las pruebas de pago\nnecesitan la clave falsa. " + strings.Repeat("x", 900), true},
		{"Otra versión", false},
	} {
		if kept, err := e.svc.KeepIncidentClosingNote(ctx, e.cp, who, 7, c.body); err != nil || kept != c.kept {
			t.Fatalf("%d: %v %v", k, kept, err)
		}
	}
	// El #1 no se confunde con el #12.
	for _, id := range []int64{12, 1} {
		if kept, err := e.svc.KeepIncidentClosingNote(ctx, e.cp, who, id, "causa"); err != nil || !kept {
			t.Fatalf("#%d: %v %v", id, kept, err)
		}
	}
	notes, err := e.svc.SwarmNotes(ctx, e.cp, issues.SwarmNoteFilter{Search: "incidente #7:"})
	if err != nil || len(notes) != 1 || notes[0].By != "ana" || strings.Contains(notes[0].Text, "\n") ||
		len([]rune(notes[0].Text)) > issues.SwarmNoteMaxText || !notes[0].ExpiresAt.After(notes[0].CreatedAt) {
		t.Fatalf("notas: %v %+v", err, notes)
	}
}

// El de un tronco de versión va a la cola aparte del de principal con su mismo número, y cada tronco cierra solo los suyos.
func TestIncidenteDeVersionALaCola(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	v1 := jigd.WithTrunk(ctx, "v1")
	ana := conv.User(e.ana.ID, "ana")
	in := jigd.Incident{ID: 7, Suspects: []uint64{5}}
	main, created, err := e.svc.QueueIncident(ctx, e.cp, ana, issues.IncidentTaskOf(e.cp, in))
	if err != nil || !created {
		t.Fatalf("el de principal: %v %v", created, err)
	}
	version, created, err := e.svc.QueueIncident(ctx, e.cp, ana, issues.IncidentTaskOf(e.cp, in).OnTrunk("v1"))
	if err != nil || !created || version == main {
		t.Fatalf("el de la versión: #%d #%d %v %v", version, main, created, err)
	}
	for c, want := range map[context.Context]int{ctx: main, v1: version} {
		if n, err := e.svc.IncidentIssue(c, e.cp, 7); err != nil || n != want {
			t.Fatalf("issue de %q: #%d %v", jigd.TrunkOf(c), n, err)
		}
		if all, err := e.svc.IncidentIssues(c, e.cp); err != nil || len(all) != 1 || all[7] != want {
			t.Fatalf("issues de %q: %v %v", jigd.TrunkOf(c), all, err)
		}
	}
	var body string
	if err := e.pool.QueryRow(ctx, "SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND body LIKE '%v1%'", e.proj.ID).Scan(&body); err != nil ||
		!strings.Contains(body, "--trunk v1") || !strings.Contains(body, "--tronco v1") || !strings.Contains(body, "troncos?tronco=v1#incidente-7") {
		t.Fatalf("el issue dice de qué tronco es: %v %q", err, body)
	}
	// principal en verde no cierra el de la versión, y al revés.
	if err := e.svc.CloseGreenIncidents(ctx, e.cp, jigd.VerifyFull{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, e.cp, version); err != nil || !i.Open() {
		t.Fatalf("el de la versión sigue: %v %+v", err, i)
	}
	if i, err := e.svc.Get(ctx, e.cp, main); err != nil || i.Open() {
		t.Fatalf("el de principal se cierra: %v %+v", err, i)
	}
	if err := e.svc.CloseGreenIncidents(v1, e.cp, jigd.VerifyFull{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, e.cp, version); err != nil || i.Open() {
		t.Fatalf("la versión en verde cierra el suyo: %v %+v", err, i)
	}
}

// Un tronco de versión que se cierra en rojo no deja su issue en la cola para siempre.
func TestIncidenteDeTroncoCerrado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	in := jigd.Incident{ID: 7, Suspects: []uint64{5}}
	main, _, err := e.svc.QueueIncident(ctx, e.cp, ana, issues.IncidentTaskOf(e.cp, in))
	if err != nil {
		t.Fatal(err)
	}
	version, _, err := e.svc.QueueIncident(ctx, e.cp, ana, issues.IncidentTaskOf(e.cp, in).OnTrunk("v1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CloseIncidentsOfClosedTrunk(ctx, e.cp, "v1"); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, e.cp, version); err != nil || i.Open() {
		t.Fatalf("el del tronco cerrado se cierra: %v %+v", err, i)
	}
	if i, err := e.svc.Get(ctx, e.cp, main); err != nil || !i.Open() {
		t.Fatalf("el de principal sigue: %v %+v", err, i)
	}
}
