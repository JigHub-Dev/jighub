package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/webhooks"
)

const eventsPath = "/api/v1/projects/acme/abierto/events"

func (f *fixture) hubEvent(t *testing.T, p store.Project, kind, key string) {
	t.Helper()
	if _, err := f.q.InsertHubEvent(context.Background(), store.InsertHubEventParams{ProjectID: &p.ID, Kind: kind, Title: key, Data: []byte("{}"), DedupeKey: p.Slug + ":" + key}); err != nil {
		t.Fatal(err)
	}
}

// poll pide eventos y devuelve sus títulos, los datos en bruto y el cursor para seguir.
func (f *fixture) poll(t *testing.T, path, token string) (titles []string, raw string, next string) {
	t.Helper()
	code, obj, arr := f.send("GET", path, token, "")
	if code != 200 {
		t.Fatalf("%s: %d %v", path, code, obj)
	}
	for _, x := range arr {
		titles = append(titles, x.(map[string]any)["title"].(string))
	}
	b, _ := json.Marshal(arr)
	next, _ = obj["next_cursor"].(string)
	if next == "" {
		t.Fatalf("%s: next_cursor debe venir siempre: %v", path, obj)
	}
	return titles, string(b), next
}

func TestEventsStartNowAndCursor(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.hubEvent(t, f.pub, "land", "viejo")
	got, _, cursor := f.poll(t, eventsPath+"?start=now", "")
	if len(got) != 0 {
		t.Fatalf("start=now no devuelve nada: %v", got)
	}
	f.hubEvent(t, f.pub, "land", "nuevo")
	got, _, cursor = f.poll(t, eventsPath+"?cursor="+cursor, "")
	if strings.Join(got, ",") != "nuevo" {
		t.Fatalf("desde el cursor: %v", got)
	}
	got, _, again := f.poll(t, eventsPath+"?cursor="+cursor, "")
	if len(got) != 0 || again != cursor {
		t.Fatalf("al día, el cursor no se mueve ni se repite nada: %v", got)
	}
	if code, obj, _ := f.send("GET", eventsPath+"?start=ayer", "", ""); code != 400 {
		t.Fatalf("start desconocido: %d %v", code, obj)
	}
}

// Las clases que no se publican no dejan páginas vacías cuando detrás hay algo que sí.
func TestEventsInternalKindsDoNotHideTheRest(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	for _, k := range []string{"a", "b", "c"} {
		f.hubEvent(t, f.pub, "mencion", k)
	}
	f.hubEvent(t, f.pub, "land", "publico")
	if got, _, _ := f.poll(t, eventsPath+"?limit=1", ""); strings.Join(got, ",") != "publico" {
		t.Fatalf("primera página: %v", got)
	}
}

func TestEventsOnlyWhatTheTokenCanReadNow(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	priv := "/api/v1/projects/acme/cerrado/events"
	f.hubEvent(t, f.priv, "land", "secreto")

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	got, _, cursor := f.poll(t, priv, ana)
	if len(got) != 1 {
		t.Fatalf("con acceso: %v", got)
	}
	for nombre, tok := range map[string]string{"anónimo": "", "sin acceso": f.token(t, f.beto, f.beto, authz.ProjectRead)} {
		if code, obj, _ := f.send("GET", priv, tok, ""); code != 404 {
			t.Errorf("%s: %d %v", nombre, code, obj)
		}
	}
	// Un token limitado a un proyecto no ve otro, ni siquiera uno público.
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.priv.ID}})
	if err != nil {
		t.Fatal(err)
	}
	f.poll(t, priv, only)
	if code, obj, _ := f.send("GET", eventsPath, only, ""); code != 404 {
		t.Fatalf("token de otro proyecto: %d %v", code, obj)
	}
	// Perder el acceso corta también a quien ya tenía un cursor.
	f.hubEvent(t, f.priv, "land", "posterior")
	if _, err := f.pool.Exec(ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", f.priv.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("GET", priv+"?cursor="+cursor, ana, ""); code != 404 {
		t.Fatalf("tras perder el acceso: %d %v", code, obj)
	}
}

// Lo que anota el Bridge no guarda texto de nadie, y la cuenta y la dirección se resuelven al leer.
func TestEventsFromBridgeCarryNoText(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	cs.Register(conv.Kind{Name: "issue", Path: func(k string) string { return "/issues/" + k }})
	b := webhooks.Bridge{S: wh, Conv: cs}
	id := uuid.New()
	sub := conv.Subject{Project: conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: f.org.Slug, Slug: f.pub.Slug}, Kind: "issue", Key: "7"}
	b.Hook(ctx, conv.Occurrence{Subject: sub, Actor: conv.User(f.beto.ID, "beto"), Kind: "comment", CommentID: &id, Body: "zzcuerpo"})
	b.CheckReported(ctx, f.pub, checks.Check{Tx: 3, Name: "ci/build", State: "failure", Summary: "zzresumen", URL: "https://ci.example.com/1",
		ReportedBy: checks.Actor{Kind: "user", ID: &f.beto.ID, Name: "beto"}})
	// Un enlace de la CI que empieza como los del proyecto tampoco deja su cola en el feed.
	b.CheckReported(ctx, f.pub, checks.Check{Tx: 4, Name: "ci/lint", State: "failure", URL: "https://hub.example.com/acme/abierto/zzcola",
		ReportedBy: checks.Actor{Kind: "user", ID: &f.beto.ID, Name: "beto"}})

	_, raw, _ := f.poll(t, eventsPath, "")
	if strings.Contains(raw, "zz") || strings.Contains(raw, "actor_id") || strings.Contains(raw, "ci.example.com") {
		t.Fatalf("no lleva texto ni datos internos: %s", raw)
	}
	for _, want := range []string{`"type":"comment.created"`, `"type":"check.reported"`, `"actor":"beto"`,
		`"url":"https://hub.example.com/acme/abierto/issues/7"`, `"url":"https://hub.example.com/acme/abierto/cambio/3"`, `"url":"https://hub.example.com/acme/abierto/cambio/4"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
}

// Una versión publicada dice quién, para que un bot no reaccione a la suya.
func TestEventsOfReleaseCarryTheActor(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	ctx := context.Background()
	if _, err := f.q.InsertRelease(ctx, store.InsertReleaseParams{ProjectID: f.pub.ID, Trunk: "principal", Tag: "v1", Tx: 3, Title: "v1", Summary: []byte("{}"),
		State: "published", CreatedBy: "beto", CreatedByID: &f.beto.ID}); err != nil {
		t.Fatal(err)
	}
	webhooks.Bridge{S: wh}.ReleasePublished(ctx, f.pub, releases.Release{Tag: "v1", Tx: 3, CreatedBy: "beto"})
	_, raw, _ := f.poll(t, eventsPath, "")
	if !strings.Contains(raw, `"type":"release.published"`) || !strings.Contains(raw, `"actor":"beto"`) {
		t.Fatalf("la versión sale sin quién: %s", raw)
	}
}

func TestEventsOfHiddenDiscussionAreNotListed(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	svc := f.withCommunity()
	ctx := context.Background()
	if _, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.ana, Category: "general", Title: "Una pregunta", IsMaintainer: true}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(f.pool, f.q)
	cs.Register(conv.Kind{Name: "discussion", Path: func(k string) string { return "/discusiones/" + k }})
	id := uuid.New()
	sub := conv.Subject{Project: conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: f.org.Slug, Slug: f.pub.Slug}, Kind: "discussion", Key: "1"}
	webhooks.Bridge{S: wh, Conv: cs}.Hook(ctx, conv.Occurrence{Subject: sub, Actor: conv.User(f.ana.ID, "ana"), Kind: "comment", CommentID: &id})
	if got, _, _ := f.poll(t, eventsPath, ""); len(got) != 1 {
		t.Fatalf("a la vista: %v", got)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE discussions SET hidden = true WHERE project_id = $1", f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := f.poll(t, eventsPath, ""); len(got) != 0 {
		t.Fatalf("oculta: %v", got)
	}
}

// El cursor no salta nada: mientras un evento del proyecto no se confirma, el siguiente no toma su id.
func TestEventIDsFollowCommitOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in := func(key string) store.InsertHubEventParams {
		return store.InsertHubEventParams{ProjectID: &f.pub.ID, Kind: "land", Title: key, Data: []byte("{}"), DedupeKey: "orden:" + key}
	}
	first, err := store.New(tx).InsertHubEvent(ctx, in("uno"))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		ev  store.Event
		err error
	}
	done := make(chan result, 1)
	go func() {
		ev, err := f.q.InsertHubEvent(ctx, in("dos"))
		done <- result{ev, err}
	}()
	select {
	case r := <-done:
		t.Fatalf("el segundo no debía confirmarse antes que el primero: %+v %v", r.ev, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || r.ev.ID <= first.ID {
		t.Fatalf("orden: primero %d, segundo %d (%v)", first.ID, r.ev.ID, r.err)
	}
}
