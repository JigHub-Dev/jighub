package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// El recorrido de quien llega de fuera a un proyecto público, hasta ver su cambio dentro. Uno por camino: una persona por las
// pantallas y un agente por la API. En los dos, quien mantiene pide cambios, llega otra versión, la acepta y la une.

const recorridoURL = autoWebBase + "/1"

// acepta es la parte de quien mantiene, después de la versión corregida.
func acepta(t *testing.T, a *autoWeb) {
	t.Helper()
	a.as("diego")
	if b := a.get(t, recorridoURL).Body.String(); !strings.Contains(b, "Falta que @diego mire la versión nueva") {
		t.Fatal("con la versión corregida subida, lo que falta es que la mire quien pidió cambios")
	}
	if w := a.postForm(t, recorridoURL+"/veredicto", url.Values{"version": {"2"}, "veredicto": {"approve"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("visto bueno: %d %s", w.Code, w.Body.String())
	}
	if w := a.postSeen(t, recorridoURL+"/unir", url.Values{"version": {"2"}, "titulo": {"Una guía"}}); w.Code != http.StatusSeeOther || a.pr().State != proposals.StateMerged {
		t.Fatalf("unir: %d %s", w.Code, a.pr().State)
	}
}

func TestRecorridoDeUnaPersonaQueContribuye(t *testing.T) {
	a := newAutoWeb(t)
	a.srv.Proposals().SetHub(notify.New(a.q, notify.AuthzDirectory{Q: a.q, A: authz.New(a.q)}, nil))
	a.as("")
	if b := a.get(t, "/equipo/jig/contribuir").Body.String(); !strings.Contains(b, "proponer sí") {
		t.Fatal("sin cuenta se dice cómo contribuir")
	}
	a.propose("ext") // tiene cuenta y ningún rol
	a.as("diego")
	if w := a.postForm(t, recorridoURL+"/veredicto", url.Values{"version": {"1"}, "veredicto": {"request_changes"}, "texto": {"falta un ejemplo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir cambios: %d", w.Code)
	}
	a.as("ext")
	if b := a.get(t, recorridoURL).Body.String(); !strings.Contains(b, "falta un ejemplo") || !strings.Contains(b, "corrige y sube una versión") {
		t.Fatal("quien propuso ve lo que piden y qué hacer")
	}
	if w := a.postForm(t, recorridoURL+"/actualizar", url.Values{"version": {"1"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n\nUn ejemplo.\n", "", ""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir versión: %d %s", w.Code, w.Body.String())
	}
	acepta(t, a)
	a.as("ext")
	if b := a.get(t, recorridoURL).Body.String(); !strings.Contains(b, "Entró al tronco como") {
		t.Fatal("quien propuso ve que entró")
	}
	var avisos int
	if err := a.pl.QueryRow(context.Background(), `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE u.handle = 'ext'`).Scan(&avisos); err != nil || avisos == 0 {
		t.Fatalf("quien propuso recibe su aviso: %d %v", avisos, err)
	}
}

func TestRecorridoDeUnAgenteQueContribuye(t *testing.T) {
	a := newAutoWeb(t)
	ctx := context.Background()
	ext, err := a.q.GetUserByHandle(ctx, "ext")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := a.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ext.ID})
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := tokens.New(a.pl, authz.New(a.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ext), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: bot, Name: "recorrido", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectPropose}})
	if err != nil {
		t.Fatal(err)
	}
	api := func(method, path, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, origin+"/api/v1/projects/equipo/jig/proposals"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	api(http.MethodPost, "", `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`, http.StatusCreated)
	a.as("diego")
	if w := a.postForm(t, recorridoURL+"/veredicto", url.Values{"version": {"1"}, "veredicto": {"request_changes"}, "texto": {"falta un ejemplo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir cambios: %d", w.Code)
	}
	if b := api(http.MethodGet, "/1/verdicts", "", http.StatusOK); !strings.Contains(b, `"blocking":["diego"]`) {
		t.Fatalf("el agente ve quién pide cambios: %s", b)
	}
	if b := api(http.MethodGet, "/1/comments", "", http.StatusOK); !strings.Contains(b, "falta un ejemplo") {
		t.Fatalf("y qué pide: %s", b)
	}
	api(http.MethodPost, "/1/versions", `{"version":1,"files":[{"path":"docs/guia.md","content":"# Guía\n\nUn ejemplo.\n"}]}`, http.StatusOK)
	acepta(t, a)
	if b := api(http.MethodGet, "/1", "", http.StatusOK); !strings.Contains(b, `"state":"merged"`) {
		t.Fatalf("el agente ve que entró: %s", b)
	}
}
