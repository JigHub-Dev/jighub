package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAvisaUnaVezAlDiaDeQueElTokenVence(t *testing.T) {
	vence := time.Now().Add(3*24*time.Hour + time.Hour).UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(cabeceraVencimiento, vence)
		_, _ = io.WriteString(w, `{"handle":"bot","kind":"agent"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "quien")
	if code != 0 || strings.Count(errs, "vence en 3 días") != 1 || !strings.Contains(errs, "tu responsable") {
		t.Fatalf("la primera: %d %q", code, errs)
	}
	if strings.Contains(out, "vence en") {
		t.Fatalf("el aviso no va por la salida normal: %q", out)
	}
	if code, _, errs = correr(dir, "quien", "--json"); code != 0 || strings.Contains(errs, "vence en") {
		t.Fatalf("la segunda del mismo día: %d %q", code, errs)
	}
	// Otro día vuelve a avisar.
	ruta := filepath.Join(dir, archivoAvisados)
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatal(err)
	}
	var avisados map[string]string
	if err := json.Unmarshal(datos, &avisados); err != nil || len(avisados) != 1 {
		t.Fatalf("%s: %v", datos, err)
	}
	for k := range avisados {
		avisados[k] = "2000-01-01"
	}
	datos, _ = json.Marshal(avisados)
	if err := os.WriteFile(ruta, datos, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs = correr(dir, "quien"); code != 0 || !strings.Contains(errs, "vence en 3 días") {
		t.Fatalf("al día siguiente: %d %q", code, errs)
	}
}

func TestSinCabeceraNoAvisaDelToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"handle":"bot","kind":"agent"}`)
	}))
	defer srv.Close()
	code, _, errs := correr(conSesion(t, srv.URL), "quien")
	if code != 0 || strings.Contains(errs, "vence en") {
		t.Fatalf("%d %q", code, errs)
	}
}
