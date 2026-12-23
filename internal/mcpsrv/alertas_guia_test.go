package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

// Bajo un aviso o un resultado abierto sale cómo comprobar que quedó cerrado y dónde lo decide una persona.
func TestAlertaAbiertaDiceComoCerrarla(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"id":"x","state":"open","fixed_in":"2.0.0","computed":true,"tx":7}`, &seen)
	out, err := s.dependencies(ctx, depsInput{Project: "a/b", Alert: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Calculado en @7", "salga resuelto", "/a/b/dependencias"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %q", want, out)
		}
	}
	ctx, s = codeSession(http.StatusOK, `{"status":"open","checked_tx":9,"tool":"x","rule_id":"r","path":"a.go","issue":{}}`, &seen)
	out, err = s.analysisResults(ctx, analysisInput{Project: "a/b", Finding: "f"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"upload_analysis", "/a/b/analisis"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %q", want, out)
		}
	}
}

// Un «no puedes» al descartar dice en qué página lo decide una persona.
func TestDescartarSinPermisoDiceDonde(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusForbidden, `{"error":{"code":"forbidden","message":"No puedes."}}`, &seen)
	_, err := s.triageDependencyAlert(ctx, depTriageInput{Project: "a/b", Alert: "x", Action: "dismiss", Reason: "r"})
	if err == nil || !strings.Contains(err.Error(), "/a/b/dependencias") {
		t.Errorf("dependencias: %v", err)
	}
	_, err = s.triageAnalysisFinding(ctx, analysisTriageInput{Project: "a/b", Finding: "f", Action: "dismiss", Reason: "r"})
	if err == nil || !strings.Contains(err.Error(), "/a/b/analisis") {
		t.Errorf("análisis: %v", err)
	}
}
