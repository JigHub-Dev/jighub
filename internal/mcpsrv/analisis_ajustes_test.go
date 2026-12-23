package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

func init() {
	herramientas["analysis_settings"] = struct {
		args    []map[string]any
		escribe []string
	}{[]map[string]any{{"project": "a/b"}, {"project": "a/b", "gate_coverage": 80}}, []string{"PUT /api/v1/projects/a/b/analysis/settings"}}
	herramientas["delete_analysis_report"] = struct {
		args    []map[string]any
		escribe []string
	}{[]map[string]any{{"project": "a/b", "id": "00000000-0000-0000-0000-000000000001"}},
		[]string{"DELETE /api/v1/projects/a/b/analysis/reports/00000000-0000-0000-0000-000000000001"}}
}

// Cambiar un ajuste manda los cuatro, con lo leído en los demás y la marca de esa lectura; el «no» de la API llega tal cual.
func TestAjustesDeAnalisisPorMCP(t *testing.T) {
	var seen []string
	status := http.StatusOK
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPut {
			seen = append(seen, r.Header.Get("If-Match")+" "+strings.TrimSpace(string(body)))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"abc"`)
		if r.Method == http.MethodPut && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":"no","message":"Un agente puede endurecer, nunca relajar."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"gate_severity":"high","gate_coverage":70,"notify":true,"gate_all":false,"follow":true}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}

	got, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b"})
	if err != nil || len(seen) != 0 || !strings.Contains(got, "etag: abc") || !strings.Contains(got, "high o más") || !strings.Contains(got, "Sigues sus avisos") {
		t.Fatalf("leer: %v %q %v", err, got, seen)
	}
	coverage, none := 80, "none"
	if _, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b", GateCoverage: &coverage}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b", GateSeverity: &none, ETag: "vieja"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`"abc" {"gate_severity":"high","gate_coverage":80,"notify":true,"gate_all":false}`,
		`"vieja" {"gate_severity":"","gate_coverage":70,"notify":true,"gate_all":false}`,
	}
	if !slices.Equal(seen, want) {
		t.Errorf("pidió %q", seen)
	}
	bad := "enorme"
	seen = nil
	if _, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b", GateSeverity: &bad}); err == nil || len(seen) != 0 {
		t.Errorf("gravedad que no existe: %v %v", err, seen)
	}
	status = http.StatusForbidden
	if _, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b", GateSeverity: &none}); err == nil || !strings.Contains(err.Error(), "nunca relajar") {
		t.Errorf("aflojar: %v", err)
	}
	status = http.StatusPreconditionFailed
	if _, err := s.analysisSettings(ctx, analysisSettingsInput{Project: "a/b", GateCoverage: &coverage}); err == nil || !strings.Contains(err.Error(), "analysis_settings sin cambios") {
		t.Errorf("ya son otros: %v", err)
	}
}
