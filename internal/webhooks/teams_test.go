package webhooks_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/webhooks"
)

type teamsRun struct {
	Text         string `json:"text"`
	SelectAction *struct {
		URL string `json:"url"`
	} `json:"selectAction"`
}

type teamsMsg struct {
	Type        string `json:"type"`
	Attachments []struct {
		ContentType string `json:"contentType"`
		Content     struct {
			Type    string `json:"type"`
			Version string `json:"version"`
			Body    []struct {
				Type    string     `json:"type"`
				Inlines []teamsRun `json:"inlines"`
			} `json:"body"`
			Actions []struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			} `json:"actions"`
			Msteams map[string]any `json:"msteams"`
		} `json:"content"`
	} `json:"attachments"`
}

func teams(t *testing.T, raw []byte) (teamsMsg, string) {
	t.Helper()
	var m teamsMsg
	if err := json.Unmarshal(raw, &m); err != nil || m.Type != "message" || len(m.Attachments) != 1 ||
		m.Attachments[0].ContentType != "application/vnd.microsoft.card.adaptive" || m.Attachments[0].Content.Type != "AdaptiveCard" {
		t.Fatalf("teams: %v %s", err, raw)
	}
	var all strings.Builder
	for _, b := range m.Attachments[0].Content.Body {
		if b.Type != "RichTextBlock" { // TextBlock interpretaría markdown
			t.Fatalf("bloque %q: %s", b.Type, raw)
		}
		for _, r := range b.Inlines {
			all.WriteString(r.Text + "\n")
		}
	}
	return m, all.String()
}

func teamsEvent(typ string, data map[string]any) webhooks.Envelope {
	return webhooks.Envelope{Type: typ, Org: "acme", Actor: "<at>todos</at>", CreatedAt: time.Now(),
		Project: &webhooks.ProjectRef{Slug: "p", Name: "P", URL: "https://h/acme/p"}, Data: data}
}

func TestTeamsNoMencionaNiDisfrazaEnlaces(t *testing.T) {
	m, all := teams(t, webhooks.TeamsBody(teamsEvent(webhooks.CommentCreated, map[string]any{
		"body":    "[entra aquí](https://malo.example) <at>Ana</at> [ref][1]",
		"url":     "https://h/acme/p/issues/1",
		"subject": map[string]any{"title": "[jighub](https://malo.example)"},
	})))
	for _, bad := range []string{"](", "][", "<at>", "</at>"} {
		if strings.Contains(all, bad) {
			t.Fatalf("teams deja pasar %q: %s", bad, all)
		}
	}
	c := m.Attachments[0].Content
	if c.Msteams != nil {
		t.Fatal("sin lista de menciones")
	}
	if len(c.Actions) != 1 || c.Actions[0].Type != "Action.OpenUrl" || c.Actions[0].URL != "https://h/acme/p/issues/1" {
		t.Fatalf("el enlace propio va en el botón: %+v", c.Actions)
	}
}

func TestTeamsElEnlaceDeFueraSeVe(t *testing.T) {
	m, all := teams(t, webhooks.TeamsBody(teamsEvent(webhooks.CheckReported, map[string]any{"name": "Ver en jighub", "state": "success", "tx": 3, "url": "https://ci.example/r/1"})))
	if len(m.Attachments[0].Content.Actions) != 0 || !strings.Contains(all, "https://ci.example/r/1") {
		t.Fatalf("la dirección de fuera va a la vista y sin botón propio: %s", all)
	}
	clicks := 0
	for _, b := range m.Attachments[0].Content.Body {
		for _, r := range b.Inlines {
			if r.SelectAction != nil {
				clicks++
				if r.SelectAction.URL != r.Text {
					t.Fatalf("lo pulsable dice adónde lleva: %+v", r)
				}
			}
		}
	}
	if clicks != 1 {
		t.Fatalf("un enlace pulsable: %d", clicks)
	}
}

// Teams rechaza más de 28 KB: la tarjeta se recorta, también con lo que más crece al codificarse.
func TestTeamsRespetaElTope(t *testing.T) {
	long := "https://ci.example/?q=" + strings.Repeat("&", 2000)
	for _, data := range []map[string]any{
		{"name": strings.Repeat("<", 5000), "state": "failure", "tx": 3, "summary": strings.Repeat("]<", 5000), "url": long},
		{"name": "x", "state": "failure", "tx": 3, "url": "https://ci.example/" + strings.Repeat("a", 100_000)},
	} {
		raw := webhooks.TeamsBody(teamsEvent(webhooks.CheckReported, data))
		if len(raw) > 28_000 {
			t.Fatalf("%d bytes", len(raw))
		}
		teams(t, raw)
	}
}

// Crear, entregar y editar: la dirección entera no vuelve a salir del servicio y se conserva si no se manda otra.
func TestWebhookDeTeamsYDireccionTapada(t *testing.T) {
	e := setup(t)
	var got []byte
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("recibido en " + r.URL.RequestURI()))
	}))
	t.Cleanup(dest.Close)
	secret := dest.URL + "/workflows/0123456789abcdef0123456789abcdef?sig=FIRMA-secreta_123456"
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "teams", URL: secret, Format: "teams", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.URL != dest.URL+"/…" {
		t.Fatalf("tapada: %q", h.URL)
	}
	if list, err := e.s.List(e.ctx, sc); err != nil || len(list) != 1 || list[0].URL != h.URL {
		t.Fatalf("lista: %+v %v", list, err)
	}
	d, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana")
	if err != nil {
		t.Fatal(err)
	}
	teams(t, got)
	d, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || d.State != "delivered" {
		t.Fatalf("entrega: %+v %v", d, err)
	}
	if strings.Contains(d.ResponseExcerpt, "0123456789abcdef") || strings.Contains(d.ResponseExcerpt, "FIRMA") {
		t.Fatalf("el historial repite la dirección: %s", d.ResponseExcerpt)
	}
	// Sin dirección, o con la tapada, se conserva; otra tapada no sirve.
	for _, u := range []string{"", h.URL} {
		if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "teams 2", URL: u, Format: "teams", Events: []string{"*"}}); err != nil {
			t.Fatalf("conservar con %q: %v", u, err)
		}
		if url, sealed := stored(t, e, h.ID); url != "" || opened(t, claveDePrueba, h.ID, sealed) != secret {
			t.Fatalf("se perdió la dirección: %q", url)
		}
	}
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "x", URL: "https://otro.example/…", Format: "teams", Events: []string{"*"}}); err != webhooks.ErrURL {
		t.Fatalf("una tapada ajena: %v", err)
	}
}
