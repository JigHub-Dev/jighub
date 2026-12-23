package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// receiver guarda los cuerpos que le entregan.
type receiver struct {
	mu   sync.Mutex
	got  []webhooks.Envelope
	raw  []string
	addr string
}

// hooked deja un webhook de la organización que recibe todo y engancha los hechos, como hace el servidor.
func hooked(t *testing.T, f *fixture, wh *webhooks.Service) *receiver {
	t.Helper()
	r := listen(t, wh, webhooks.Scope{OrgID: f.org.ID})
	hechos.AlSalir(webhooks.Bridge{S: wh, Conv: conv.New(f.pool, f.q)}.Fact)
	t.Cleanup(func() { hechos.AlSalir(nil) })
	return r
}

// listen crea en scope un webhook que recibe todo y guarda lo que le llega.
func listen(t *testing.T, wh *webhooks.Service, scope webhooks.Scope) *receiver {
	t.Helper()
	r := &receiver{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		var e webhooks.Envelope
		_ = json.Unmarshal(b, &e)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.got, r.raw = append(r.got, e), append(r.raw, string(b))
	}))
	t.Cleanup(srv.Close)
	r.addr = srv.URL
	if _, _, err := wh.Create(context.Background(), scope, nil,
		webhooks.Input{Name: "todo", URL: srv.URL, Events: []string{webhooks.Wildcard}}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *receiver) of(typ string) []webhooks.Envelope {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []webhooks.Envelope
	for _, e := range r.got {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// Lo que un agente hace por la API llega al webhook con él y con quien responde por él.
func TestElWebhookRecibeLaVisibilidadQueCambiaUnAgente(t *testing.T) {
	m := withAccounts(t)
	m.projectRole(t, m.priv, m.ana, "owner")
	m.projectRole(t, m.priv, m.bot, "contributor")
	// withAccounts ya registró las rutas de SetTools; ponerlas otra vez en la misma API entra en pánico.
	m.a = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})
	m.h = m.a
	r := hooked(t, m.fixture, m.withTools(t))
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectVisibility)
	if code, obj, _ := m.send("PUT", "/api/v1/projects/acme/cerrado/visibility", bot, `{"visibility":"public"}`); code != 200 {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	got := r.of(webhooks.ProjectVisibility)
	if len(got) != 1 {
		t.Fatalf("entregas: %d %v", len(got), r.raw)
	}
	e := got[0]
	if e.Actor != m.bot.Handle || e.Data["agent"] != m.bot.Handle || e.Data["responsible"] != m.ana.Handle ||
		e.Data["from"] != "private" || e.Data["to"] != "public" || e.Project == nil || e.Project.Slug != "cerrado" {
		t.Fatalf("%+v", e)
	}
}

// Un tablero publicado lleva su número y la dirección de la organización, aunque quien llama solo traiga parte del proyecto.
func TestElWebhookRecibeElTableroPublicado(t *testing.T) {
	f := setup(t)
	r := hooked(t, f, f.withTools(t))
	hechos.Anotar(context.Background(), f.q, store.Project{ID: f.priv.ID, OrgID: f.org.ID}, hechos.BoardPublished,
		authz.ActorOf(f.ana), map[string]any{"number": 3})
	got := r.of(webhooks.BoardPublished)
	if len(got) != 1 || got[0].Data["url"] != "https://hub.example.com/acme/tableros/3" || got[0].Actor != f.ana.Handle {
		t.Fatalf("%v", r.raw)
	}
}
