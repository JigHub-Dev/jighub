package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Escribirle desde Inicio a un agente atascado: se vuelve a Inicio (no a la portada del proyecto, que pide jig), la fila dice
// qué fue del recado y, si ya no está atascado o no se guardó, se dice.
func TestRecadoDesdeInicio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	svc := issues.New(e.pool(t), e.q, conv.New(e.pool(t), e.q), labels.New(e.q, conv.New(e.pool(t), e.q)))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	me := issues.Taker{Actor: conv.Actor{UserID: &ana.ID, Name: "ana", Kind: "human"}, Owner: ana.ID, Agent: "claude-1"}
	say := func(line string, stuck bool) {
		t.Helper()
		if _, err := svc.SayProgress(ctx, cp, me, line, stuck); err != nil {
			t.Fatal(err)
		}
	}
	inicio := func() string { return body(e.get(t, "/?trozo=arriba")) }
	// send manda el recado como la fila de Inicio y devuelve el aviso que deja.
	send := func(text string) string {
		t.Helper()
		w := e.postForm(t, "/equipo/jig/enjambre/recados?volver=%2F", url.Values{"volver": {"/"}, "agente": {"claude-1"}, "texto": {text}})
		goesTo(t, w, "/")
		return avisoOf(t, w)
	}
	pending := func() []issues.Errand {
		t.Helper()
		got, err := svc.PendingErrands(ctx, issues.ErrandReader{Accounts: []uuid.UUID{ana.ID}, Agent: "claude-1"}, true)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	say("no sé qué límite poner", true)
	out := inicio()
	for _, want := range []string{"@claude-1 dice que está atascado: «no sé qué límite poner»", "Mandarle un recado", `name="volver" value="/"`, `maxlength="500"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("la fila no dice %q: %.1500s", want, out)
		}
	}
	nada(t, "la fila antes de enviar", out, "Ayudar a", "Tu recado «")

	if got := send(strings.Repeat("a", 501)); !strings.HasPrefix(got, "peligro|") || !strings.Contains(got, "500 caracteres") || len(pending()) != 0 {
		t.Fatalf("un recado demasiado largo: %q", got)
	}
	if got := send("pon 5 reintentos."); !strings.HasPrefix(got, "ok|Recado guardado para @claude-1.") {
		t.Fatalf("al guardar: %q", got)
	}
	out = inicio()
	for _, want := range []string{"Tu recado «pon 5 reintentos» aún no le ha llegado", "Mandarle otro recado"} {
		if !strings.Contains(out, want) {
			t.Errorf("sin llegar, la fila no dice %q", want)
		}
	}
	sent := pending()
	if len(sent) != 1 {
		t.Fatalf("guardado: %+v", sent)
	}
	if err := svc.ErrandsSent(ctx, []uuid.UUID{sent[0].ID}); err != nil {
		t.Fatal(err)
	}
	if out = inicio(); !strings.Contains(out, "Tu recado «pon 5 reintentos» le llegó; aún no ha confirmado") {
		t.Error("entregado sin acuse no se dice")
	}
	if _, err := svc.AckErrand(ctx, issues.ErrandReader{Accounts: []uuid.UUID{ana.ID}, Agent: "claude-1"}, sent[0].ID); err != nil {
		t.Fatal(err)
	}
	if out = inicio(); !strings.Contains(out, "Ya leyó tu recado «pon 5 reintentos».") {
		t.Error("leído no se dice")
	}

	// Sigue: la fila se va. Quien envía desde una página vieja no cree que le está esperando.
	svc.Now = func() time.Time { return time.Now().Add(time.Minute) }
	say("probando con 5", false)
	nada(t, "Inicio cuando ya sigue", inicio(), "claude-1")
	if got := send("y con espera creciente"); !strings.HasPrefix(got, "aviso|") || !strings.Contains(got, "ya no dice que está atascado") {
		t.Errorf("cuando ya no está atascado: %q", got)
	}
}

// avisoOf es el aviso de una sola vez que deja una respuesta: «clase|texto».
func avisoOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_aviso" && c.Value != "" {
			b, err := base64.RawURLEncoding.DecodeString(c.Value)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("la respuesta no deja aviso: %d %q", w.Code, w.Header().Get("Location"))
	return ""
}

// Contestar en una fila deja en Inicio, con el aviso de la respuesta, en vez de mandar a la portada del proyecto.
func TestContestarDesdeInicioDejaEnInicio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	svc := issues.New(e.pool(t), e.q, conv.New(e.pool(t), e.q), labels.New(e.q, conv.New(e.pool(t), e.q)))
	q, err := svc.Ask(ctx, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"},
		issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"}, issues.AskInput{Text: "¿3 o 5?", Options: []string{"3", "5"}})
	if err != nil {
		t.Fatal(err)
	}
	action := "/equipo/jig/preguntas/" + q.ID.String()
	expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, `action="`+action+`?volver=%2F"`, `name="volver" value="/"`)
	w := e.cpost(t, action+"?volver=%2F", url.Values{"opcion": {"1"}, "volver": {"/"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("contestar: %d %s", w.Code, w.Header().Get("Location"))
	}
	// El aviso se lee en Inicio, en el idioma de quien mira.
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	r.Header.Set("Accept-Language", "en")
	r.AddCookie(e.cookie)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, r)
	if !strings.Contains(got.Body.String(), textos.IssuesNAvisoPreguntaRespondida.En(idioma.EN)) {
		t.Fatalf("Inicio no dice en inglés que la respuesta se envió:\n%s", got.Body.String())
	}
}
