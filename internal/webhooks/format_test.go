package webhooks_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// El texto de la gente no menciona a nadie ni disfraza enlaces en Slack ni en Discord.
func TestElTextoDeLaGenteNoMencionaNiDisfrazaEnlaces(t *testing.T) {
	ev := webhooks.Envelope{Type: webhooks.CommentCreated, Org: "acme", Actor: "<!channel>", CreatedAt: time.Now(),
		Project: &webhooks.ProjectRef{Slug: "p", Name: "P", URL: "https://h/acme/p"},
		Data: map[string]any{"body": "@everyone <@U1> [entra aquí](https://malo.example) <https://malo.example|jighub>",
			"url": "https://h/acme/p/issues/1", "subject": map[string]any{"title": "<!here> @channel"}}}
	sl := string(webhooks.SlackBody(ev))
	// json.Marshal escribe `<` como \u003c: se mira lo decodificado.
	var slack struct {
		Text   string `json:"text"`
		Blocks []struct {
			Text struct {
				Text     string `json:"text"`
				Verbatim bool   `json:"verbatim"`
			} `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(sl), &slack); err != nil || len(slack.Blocks) != 2 {
		t.Fatalf("slack: %v %s", err, sl)
	}
	all := slack.Text + slack.Blocks[0].Text.Text + slack.Blocks[1].Text.Text
	for _, bad := range []string{"<!", "<@", "<https://malo", "@everyone", "@channel"} {
		if strings.Contains(all, bad) {
			t.Fatalf("slack deja pasar %q: %s", bad, all)
		}
	}
	if !slack.Blocks[1].Text.Verbatim || !strings.Contains(slack.Blocks[0].Text.Text, "<https://h/acme/p/issues/1|") {
		t.Fatalf("slack: %s", sl)
	}
	var dc struct {
		Embeds []struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			URL         string `json:"url"`
		} `json:"embeds"`
	}
	if err := json.Unmarshal(webhooks.DiscordBody(ev), &dc); err != nil || len(dc.Embeds) != 1 {
		t.Fatalf("discord: %v", err)
	}
	if d := dc.Embeds[0].Description; !strings.Contains(d, `\[entra aquí\](`) || !strings.Contains(d, `\<@U1>`) {
		t.Fatalf("discord: %s", d)
	}
}

// El título de un check lo pone la CI: con un enlace de fuera, la dirección va a la vista y no detrás del título.
func TestElEnlaceDeFueraSeVe(t *testing.T) {
	ev := webhooks.Envelope{Type: webhooks.CheckReported, Org: "acme", CreatedAt: time.Now(),
		Project: &webhooks.ProjectRef{Slug: "p", Name: "P", URL: "https://h/acme/p"},
		Data:    map[string]any{"name": "Ver en jighub", "state": "success", "tx": 3, "url": "https://ci.example/x|y>"}}
	var sl struct {
		Blocks []struct {
			Text struct {
				Text string `json:"text"`
			} `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(webhooks.SlackBody(ev), &sl); err != nil || !strings.Contains(sl.Blocks[0].Text.Text, "\n<https://ci.example/x%7Cy%3E>") {
		t.Fatalf("slack: %v %+v", err, sl)
	}
	var dc struct {
		Embeds []map[string]any `json:"embeds"`
	}
	if err := json.Unmarshal(webhooks.DiscordBody(ev), &dc); err != nil || dc.Embeds[0]["url"] != nil || !strings.Contains(dc.Embeds[0]["description"].(string), "https://ci.example/") {
		t.Fatalf("discord: %v %+v", err, dc)
	}
	ev.Data["url"] = "!channel"
	if b := string(webhooks.SlackBody(ev)); strings.Contains(b, "channel") {
		t.Fatalf("lo que no es una dirección no se enlaza: %s", b)
	}
}

// Un cuerpo que no se puede preparar deja un motivo en palabras, no el mensaje de Go.
func TestElCuerpoIlegibleNoGuardaElErrorDeGo(t *testing.T) {
	e := setup(t)
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "chat", URL: "https://example.com/x", Format: "slack", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.q.InsertDelivery(e.ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: mustUUID(), EventType: webhooks.LandCreated, Payload: []byte(`{"created_at":"ayer"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Deliver(e.ctx, d.ID, 1, 1); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || got.Error != "no se pudo preparar el mensaje para este formato" {
		t.Fatalf("motivo: %q %v", got.Error, err)
	}
}
