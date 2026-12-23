package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// La lectura da el etag y la edición lo manda como If-Match; sin él se escribe como siempre.
func TestPresentacionSinPisar(t *testing.T) {
	var condition string
	changed := false
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		condition = r.Header.Get("If-Match")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"abc"`)
		if changed && r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"description":"d"}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}

	got, err := s.projectPresentation(ctx, presentationInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "etag: abc") {
		t.Fatalf("leer: %v %q", err, got)
	}
	text := "x"
	in := presentationInput{Project: "a/b", Description: &text, ETag: "abc"}
	if _, err := s.projectPresentation(ctx, in); err != nil || condition != `"abc"` {
		t.Fatalf("con etag: %v %q", err, condition)
	}
	in.ETag = ""
	if _, err := s.projectPresentation(ctx, in); err != nil || condition != "" {
		t.Fatalf("sin etag: %v %q", err, condition)
	}
	changed, in.ETag = true, "abc"
	if _, err := s.projectPresentation(ctx, in); err == nil || !strings.Contains(err.Error(), "project_presentation sin campos") {
		t.Fatalf("ya es otra: %v", err)
	}
}

// Las listas que se sustituyen enteras van con la marca de lo leído: la de quien llama o la de la lectura de la herramienta.
func TestSustituirUnaListaSinPisarPorMCP(t *testing.T) {
	var condition string
	changed := false
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			condition = r.Header.Get("If-Match")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"abc"`)
		if changed && r.Method == http.MethodPut {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste. Vuelve a leerlo."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"patterns":["v*"],"sections":[],"exclude":[],"default":true}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}

	got, err := s.releaseNoteSettings(ctx, noteSettingsInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "etag: abc") {
		t.Fatalf("leer: %v %q", err, got)
	}
	in := noteSettingsInput{Project: "a/b", Exclude: []string{"interno"}}
	if _, err := s.releaseNoteSettings(ctx, in); err != nil || condition != `"abc"` {
		t.Fatalf("la de su lectura: %v %q", err, condition)
	}
	in.ETag = "mia"
	if _, err := s.releaseNoteSettings(ctx, in); err != nil || condition != `"mia"` {
		t.Fatalf("la de quien llama: %v %q", err, condition)
	}
	if _, err := s.releaseNoteSettings(ctx, noteSettingsInput{Project: "a/b", Reset: true}); err != nil || condition != "" {
		t.Fatalf("de fábrica sin etag: %v %q", err, condition)
	}
	if _, err := s.protectMarker(ctx, "a/b", "r*"); err != nil || condition != `"abc"` {
		t.Fatalf("proteger: %v %q", err, condition)
	}
	changed = true
	if _, err := s.releaseNoteSettings(ctx, in); err == nil || !strings.Contains(err.Error(), "release_note_settings sin cambios") {
		t.Errorf("ya es otra: %v", err)
	}
	if _, err := s.protectMarker(ctx, "a/b", "r*"); err == nil || !strings.Contains(err.Error(), "Vuelve a leerlo") {
		t.Errorf("proteger con otra lista: %v", err)
	}
}
