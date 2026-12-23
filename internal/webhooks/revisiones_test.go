package webhooks_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/congelacion"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Pedir y dar una revisión avisa, sin la nota; al recoger eventos, a quién se le pidió va como cuenta y no como nombre.
func TestEventosDeRevision(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	types := []string{webhooks.ReviewRequested, webhooks.ReviewSubmitted}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "r", URL: r.srv.URL, Events: types}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	b := webhooks.Bridge{S: e.s, Conv: cs}
	cs.SetHook(b.Hook)
	sub := conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "land", Key: "3"}
	actor := conv.User(ana.ID, ana.Handle)

	cs.Tell(e.ctx, sub, actor, "review_requested", map[string]any{"who": "ana", "kind": "user", "note": "NOTA-DE-LA-PETICION"})
	cs.Tell(e.ctx, sub, actor, "reviewed", map[string]any{"body": "NOTA-DE-LA-REVISION"})

	if r.count() != 2 {
		t.Fatalf("entregas: %d, quiero 2", r.count())
	}
	for i, typ := range types {
		var env webhooks.Envelope
		if err := json.Unmarshal(r.hits[i].body, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != typ || env.Data["tx"] != float64(3) || strings.Contains(string(r.hits[i].body), "NOTA-DE") {
			t.Fatalf("entrega %d: %s", i, r.hits[i].body)
		}
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
	var data map[string]any
	if err := json.Unmarshal(rows[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["who_id"] != ana.ID.String() || data["who"] != nil {
		t.Fatalf("a quién: %s", rows[0].Data)
	}
}

// Asignar y etiquetar avisa diciendo de qué, a quién y con qué etiqueta.
func TestEventosDeAsignadoYEtiqueta(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	types := []string{webhooks.AssigneeAdded, webhooks.LabelRemoved}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "a", URL: r.srv.URL, Events: types}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	b := webhooks.Bridge{S: e.s, Conv: cs}
	cs.SetHook(b.Hook)
	sub := conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "land", Key: "5"}
	actor := conv.Agent("bot")

	cs.Tell(e.ctx, sub, actor, "assigned", map[string]any{"who": "bot", "kind": "agent"})
	cs.Tell(e.ctx, sub, actor, "unlabeled", map[string]any{"label": "urgente"})

	if r.count() != 2 {
		t.Fatalf("entregas: %d, quiero 2", r.count())
	}
	var first, second webhooks.Envelope
	if err := json.Unmarshal(r.hits[0].body, &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(r.hits[1].body, &second); err != nil {
		t.Fatal(err)
	}
	if first.Type != webhooks.AssigneeAdded || first.Data["who"] != "bot" || first.Data["tx"] != float64(5) {
		t.Fatalf("asignado: %+v", first)
	}
	if second.Type != webhooks.LabelRemoved || second.Data["label"] != "urgente" {
		t.Fatalf("etiqueta: %+v", second)
	}
}

// Un paquete publicado o retirado se recoge también, no solo sale por webhook.
func TestPaquetesEnLaActividad(t *testing.T) {
	e := setup(t)
	b := webhooks.Bridge{S: e.s}
	b.PackagePublished(e.ctx, e.p, "@org/util", "npm", "1.0.0", 3, "nadie")
	b.PackageRetracted(e.ctx, e.p, "@org/util", "npm", "1.0.0", "nadie")
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
	if data := string(rows[0].Data); !strings.Contains(data, "1.0.0") || !strings.Contains(data, "npm") {
		t.Fatalf("datos: %s", data)
	}
}

// Quien despliega se entera de una congelación; al recoger eventos van las horas, sin el motivo ni quién la puso.
func TestEventosDeCongelacion(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "f", URL: r.srv.URL, Events: []string{webhooks.FreezeCreated}}); err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	w := congelacion.Window{ID: uuid.New(), Starts: time.Now(), Ends: time.Now().Add(time.Hour), Reason: "MOTIVO-DE-LA-CONGELACION"}
	b.FreezeChanged(e.ctx, e.p.ID, w, "ana", false)
	if r.count() != 1 {
		t.Fatalf("entregas: %d, quiero 1", r.count())
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
	data := string(rows[0].Data)
	if !strings.Contains(data, w.ID.String()) || strings.Contains(data, "MOTIVO") || strings.Contains(data, "actor_id") {
		t.Fatalf("datos: %s", data)
	}
}

// La muestra de cada tipo trae datos: quien escribe una plantilla la prueba con algo dentro.
func TestCadaTipoTieneMuestra(t *testing.T) {
	s := webhooks.New(nil, webhooks.Config{BaseURL: "https://hub.example.com"})
	for _, ty := range webhooks.Types {
		out, err := s.Preview(`{"u":{{data.url}}}`, ty.Name)
		if err != nil || !strings.Contains(string(out), "https://") {
			t.Errorf("%s: sin muestra: %v %s", ty.Name, err, out)
		}
	}
}
