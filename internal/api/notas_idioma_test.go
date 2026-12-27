package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Las notas que van en respuestas correctas (cómo subir, por qué no se puede y cómo conseguirlo) salen en el idioma que pide
// quien llama, como los errores: `jh` en inglés las enseñaba en español.
func TestNotasDelServidorEnInglés(t *testing.T) {
	e := setupEmpty(t)
	e.role(t, e.ana, "maintainer")
	// Sin «entrar cambios»: así salen el aviso de la subida, el motivo de no poder entrar y el «cómo» de cada «no».
	tok := e.token(t, e.ana, e.ana, authz.ProjectCreate, authz.ProjectRead)
	pide := func(method, path, lang, body string) string {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		if w.Code > 299 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	var made struct {
		Note string `json:"upload_note"`
	}
	if err := json.Unmarshal([]byte(pide("POST", emptyURL, "en", `{"slug":"nuevo"}`)), &made); err != nil {
		t.Fatal(err)
	}
	for _, quiero := range []string{"only shows what your jig project would upload", "Coming from Git?", "“Land on the trunk”"} {
		if !strings.Contains(made.Note, quiero) {
			t.Errorf("la nota de la subida no dice %q: %s", quiero, made.Note)
		}
	}
	const base = "/api/v1/projects/acme/nuevo"
	var entry struct {
		Reasons []struct{ Reason string } `json:"reasons"`
	}
	if err := json.Unmarshal([]byte(pide("GET", base+"/land-status", "en", "")), &entry); err != nil {
		t.Fatal(err)
	}
	if len(entry.Reasons) == 0 || !strings.HasPrefix(entry.Reasons[0].Reason, "This account or this token") {
		t.Errorf("el motivo de no poder entrar: %+v", entry)
	}
	var here struct {
		Cannot     []struct{ Label, How string } `json:"cannot"`
		PeopleOnly []string                      `json:"people_only"`
	}
	if err := json.Unmarshal([]byte(pide("GET", base+"/what-can-i-do", "en", "")), &here); err != nil {
		t.Fatal(err)
	}
	texto := strings.Join(here.PeopleOnly, " · ")
	for _, c := range here.Cannot {
		texto += " · " + c.Label + " · " + c.How
	}
	if len(here.Cannot) == 0 || len(here.PeopleOnly) == 0 || strings.ContainsAny(texto, "áéíóúñ¿") || strings.Contains(texto, " de ") {
		t.Errorf("qué puedo, en inglés: %s", texto)
	}
	// Sin pedir idioma, como siempre: en español.
	if raw := pide("GET", base+"/land-status", "", ""); !strings.Contains(raw, "Esta cuenta o este token") {
		t.Errorf("sin idioma: %s", raw)
	}
}
