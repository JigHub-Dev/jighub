package webhooks_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"jighub/internal/webhooks"
)

// Un token inventado: ninguna prueba habla con Telegram.
const (
	tgKey   = "AAAAbbbbCCCCddddEEEEffff_gggg-hhh"
	tgToken = "123456:" + tgKey
)

type tgMsg struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode"`
	Preview   struct {
		IsDisabled bool `json:"is_disabled"`
	} `json:"link_preview_options"`
}

func tgSetup(t *testing.T, h http.HandlerFunc) (env, *httptest.Server) {
	t.Helper()
	e := setup(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	e.s = webhooks.New(e.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true, TelegramAPI: srv.URL})
	e.s.Inline = true
	return e, srv
}

func tgInput() webhooks.Input {
	return webhooks.Input{Name: "tg", Format: "telegram", Chat: "-1001234567890", Token: tgToken, Events: []string{"*"}}
}

func noToken(t *testing.T, what string, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), tgKey) {
		t.Fatalf("%s lleva el token: %s", what, raw)
	}
}

func TestTelegramEnviaTextoPlanoYNoEnsenaElToken(t *testing.T) {
	var path string
	var got tgMsg
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	status := http.StatusOK
	e, _ := tgSetup(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"chat":{"title":"Sala privada"}}}`))
			return
		}
		// Un destino que repite la petición: ni así queda el token.
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: ` + r.URL.Path + ` ` + tgKey + `"}`))
	})
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, tgInput())
	if err != nil {
		t.Fatal(err)
	}
	noToken(t, "crear", h)
	if h.Chat != "-1001234567890" {
		t.Fatalf("chat: %q", h.Chat)
	}
	w, err := e.q.GetWebhook(e.ctx, h.ID)
	if err != nil || strings.Contains(w.Url, "/bot") || strings.Contains(w.Url, tgKey) || bytes.Contains(w.TokenSealed, []byte(tgKey)) || len(w.TokenSealed) == 0 {
		t.Fatalf("la base: %v %q %q", err, w.Url, w.TokenSealed)
	}
	d, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/bot"+tgToken+"/sendMessage" || got.ChatID != h.Chat || got.Text == "" || got.ParseMode != "" || !got.Preview.IsDisabled {
		t.Fatalf("petición: %q %+v", path, got)
	}
	d, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || d.State != "delivered" || d.ResponseExcerpt != "" { // la respuesta trae datos del chat: no se guarda
		t.Fatalf("entrega: %+v %v", d, err)
	}

	status = http.StatusBadRequest
	d, err = e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana")
	if err != nil {
		t.Fatal(err)
	}
	d, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || !strings.HasPrefix(d.ResponseExcerpt, "Bad Request") {
		t.Fatalf("rechazo: %+v %v", d, err)
	}
	noToken(t, "el historial", d)
	if strings.Contains(logs.String(), tgKey) {
		t.Fatalf("el registro lleva el token: %s", logs.String())
	}
}

// El error de net/http lleva la dirección entera, con el token.
func TestTelegramElErrorDeRedNoLlevaElToken(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e, srv := tgSetup(t, func(http.ResponseWriter, *http.Request) {})
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, tgInput())
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	d, err := e.s.SendPing(e.ctx, h.ID, e.org, nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	d, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || d.Error == "" {
		t.Fatalf("entrega: %+v %v", d, err)
	}
	noToken(t, "el historial", d)
	if strings.Contains(logs.String(), tgKey) {
		t.Fatalf("el registro lleva el token: %s", logs.String())
	}
}

func TestTelegramRespetaRetryAfter(t *testing.T) {
	e, _ := tgSetup(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 777","parameters":{"retry_after":777}}`))
	})
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, tgInput())
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.s.SendPing(e.ctx, h.ID, e.org, nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.s.Deliver(e.ctx, d.ID, 2, webhooks.MaxAttempts)
	if err != nil || !res.Retry || res.After != 777*time.Second {
		t.Fatalf("429: %+v %v", res, err)
	}
}

func TestTelegramValidaYCambiaDeFormato(t *testing.T) {
	e, _ := tgSetup(t, func(http.ResponseWriter, *http.Request) {})
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	for want, edit := range map[error]func(*webhooks.Input){
		webhooks.ErrTelegramToken: func(in *webhooks.Input) { in.Token = "" },
		webhooks.ErrTelegramChat:  func(in *webhooks.Input) { in.Chat = "grupo de guardia" },
		webhooks.ErrTelegramURL:   func(in *webhooks.Input) { in.URL = "https://ejemplo.com/x" },
		webhooks.ErrURLIsTelegram: func(in *webhooks.Input) {
			in.Format, in.URL = "json", "https://api.telegram.org/bot"+tgToken+"/sendMessage"
		},
	} {
		in := tgInput()
		edit(&in)
		if _, _, err := e.s.Create(e.ctx, sc, nil, in); err != want {
			t.Fatalf("quería %v, hay %v", want, err)
		}
	}
	for _, bad := range []string{"123456:" + tgKey + "/../getUpdates", "123456:" + tgKey + "?a=1", "sin-dos-puntos"} {
		in := tgInput()
		in.Token = bad
		if _, _, err := e.s.Create(e.ctx, sc, nil, in); err != webhooks.ErrTelegramToken {
			t.Fatalf("token %q: %v", bad, err)
		}
	}
	h, _, err := e.s.Create(e.ctx, sc, nil, tgInput())
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.q.GetWebhook(e.ctx, h.ID)
	// Sin token ni chat se conservan.
	if h, err = e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "tg 2", Format: "telegram", URL: h.URL, Events: []string{"*"}}); err != nil || h.Chat != "-1001234567890" {
		t.Fatalf("conservar: %+v %v", h, err)
	}
	if after, _ := e.q.GetWebhook(e.ctx, h.ID); !bytes.Equal(after.TokenSealed, before.TokenSealed) {
		t.Fatal("se perdió el token")
	}
	// Salir de Telegram pide una dirección y borra el token; volver lo pide otra vez.
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "s", Format: "slack", URL: h.URL, Events: []string{"*"}}); err != webhooks.ErrURL {
		t.Fatalf("sin dirección: %v", err)
	}
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "s", Format: "slack", URL: "https://ejemplo.com/x", Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if w, _ := e.q.GetWebhook(e.ctx, h.ID); len(w.TokenSealed) != 0 || w.TelegramChat != "" {
		t.Fatalf("queda el token: %+v", w)
	}
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "t", Format: "telegram", Chat: "@guardia", Events: []string{"*"}}); err != webhooks.ErrTelegramToken {
		t.Fatalf("sin token: %v", err)
	}
}

func TestTelegramNoMencionaNiPasaDelTope(t *testing.T) {
	var m tgMsg
	raw := webhooks.TelegramBody(teamsEvent(webhooks.CommentCreated, map[string]any{
		"body":    "@ana_admin /borrar tg://user?id=1 [aquí](https://malo.example) <b>x</b>",
		"url":     "https://h/acme/p/issues/1",
		"subject": map[string]any{"title": "@todos /start"},
	}), "1")
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"@ana", "@todos", "/borrar", "/start", "tg://"} {
		if strings.Contains(m.Text, bad) {
			t.Fatalf("pasa %q: %q", bad, m.Text)
		}
	}
	if m.ParseMode != "" || !strings.Contains(m.Text, "https://h/acme/p/issues/1") {
		t.Fatalf("texto plano con la dirección a la vista: %+v", m)
	}
	link := "https://ci.example/" + strings.Repeat("a", 1900)
	raw = webhooks.TelegramBody(teamsEvent(webhooks.CheckReported, map[string]any{
		"name": strings.Repeat("😀", 3000), "state": "failure", "tx": 3, "summary": strings.Repeat("😀", 9000), "url": link,
	}), "1")
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if n := len(utf16.Encode([]rune(m.Text))); n > 4096 || !strings.Contains(m.Text, link) {
		t.Fatalf("%d unidades, o se perdió la dirección", n)
	}
}
