package api_test

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// sendFile manda un archivo como cuerpo y devuelve el estado y la respuesta.
func (f *fixture) sendFile(method, path, token, contentType, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// Subir, reemplazar y borrar adjuntos por la API pide lo mismo que en la web: project.land, y en una versión publicada con un
// nombre protegido, quien mantiene y con project.settings en el token.
func TestReleaseAssetsAPI(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub) // proteger un nombre pide quien mantiene
	base := "/api/v1/projects/acme/abierto"
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	short := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	full := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	const bin = "application/octet-stream"
	if code, o, _ := f.send("POST", base+"/releases", short, `{"tag":"v1.0","tx":4}`); code != 201 {
		t.Fatalf("borrador: %d %v", code, o)
	}
	asset := base + "/releases/v1.0/assets/app.bin"

	if code, out := f.sendFile("POST", asset, "", bin, "uno"); code != 401 {
		t.Fatalf("sin token: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset, reader, bin, "uno"); code != 403 {
		t.Fatalf("solo lectura: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset, short, "multipart/form-data; boundary=x", "uno"); code != 415 {
		t.Fatalf("tipo: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", base+"/releases/no-hay/assets/app.bin", short, bin, "uno"); code != 404 {
		t.Fatalf("sin versión: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset, short, bin, "uno"); code != 201 || !strings.Contains(out, `"format":"upload"`) {
		t.Fatalf("subir: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset, short, bin, "dos"); code != 422 {
		t.Fatalf("repetido sin replace: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset+"?replace=true", short, bin, "dos y más"); code != 201 {
		t.Fatalf("reemplazar: %d %s", code, out)
	}
	code, o, _, _ := f.get(base+"/releases/v1.0", short)
	if code != 200 || len(o["assets"].([]any)) != 1 {
		t.Fatalf("la versión lista su adjunto: %d %v", code, o)
	}
	// De qué @N es, quién lo subió, cuándo, y dónde están las sumas de todo.
	a0 := o["assets"].([]any)[0].(map[string]any)
	if a0["tx"] != float64(4) || a0["uploaded_by"] == nil || a0["built_at"] == nil || len(a0["sha256"].(string)) != 64 {
		t.Fatalf("datos del adjunto: %v", a0)
	}
	if sums, _ := o["sha256sums_url"].(string); !strings.HasSuffix(sums, "/versiones/v1.0/descargar/SHA256SUMS") {
		t.Fatalf("sumas: %v", o["sha256sums_url"])
	}
	// Los adjuntos de un borrador no se ven sin poder hacer land.
	if code, out := f.sendFile("DELETE", asset, reader, "", ""); code != 403 {
		t.Fatalf("borrar con solo lectura: %d %s", code, out)
	}

	// Publicada y con nombre protegido: solo quien mantiene, con el permiso en el token.
	if code, o, _ := f.send("PUT", base+"/protected-markers", full, `{"patterns":["v*"]}`); code != 200 {
		t.Fatalf("proteger: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v1.0/publish", full, ""); code != 200 {
		t.Fatalf("publicar: %d %v", code, o)
	}
	if code, out := f.sendFile("POST", base+"/releases/v1.0/assets/otro.bin", short, bin, "x"); code != 403 {
		t.Fatalf("subir a protegida: %d %s", code, out)
	}
	if code, out := f.sendFile("POST", asset+"?replace=true", short, bin, "x"); code != 403 {
		t.Fatalf("reemplazar en protegida: %d %s", code, out)
	}
	if code, out := f.sendFile("DELETE", asset, short, "", ""); code != 403 {
		t.Fatalf("borrar de protegida: %d %s", code, out)
	}
	if code, out := f.sendFile("DELETE", base+"/releases/v1.0/assets/abierto-v1.0.zip", full, "", ""); code != 404 {
		t.Fatalf("lo generado no se borra: %d %s", code, out)
	}
	if code, out := f.sendFile("DELETE", asset, full, "", ""); code != 204 {
		t.Fatalf("borrar: %d %s", code, out)
	}
	if code, out := f.sendFile("DELETE", asset, full, "", ""); code != 404 {
		t.Fatalf("borrar dos veces: %d %s", code, out)
	}
}

// fillsDisk entrega un archivo en dos partes y marca el disco como lleno entre una y otra.
type fillsDisk struct {
	t    *testing.T
	flag string
	n    int
}

func (f *fillsDisk) Read(p []byte) (int, error) {
	f.n++
	switch f.n {
	case 1:
		return copy(p, "primera parte"), nil
	case 2:
		if err := os.WriteFile(f.flag, nil, 0o644); err != nil {
			f.t.Fatal(err)
		}
		authz.WatchDiskFile(f.flag) // sin esperar a la mirada periódica
		return copy(p, "segunda parte"), nil
	}
	return 0, io.EOF
}

// Un adjunto que ya estaba llegando cuando se marca el disco lleno se corta: no queda ni el archivo ni su fila, y al reemplazar
// sigue el que había.
func TestReleaseAssetCutWhenDiskFills(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	const bin = "application/octet-stream"
	if code, o, _ := f.send("POST", base+"/releases", tok, `{"tag":"v1.0","tx":4}`); code != 201 {
		t.Fatalf("borrador: %d %v", code, o)
	}
	if code, out := f.sendFile("POST", base+"/releases/v1.0/assets/app.bin", tok, bin, "el que estaba"); code != 201 {
		t.Fatalf("subir: %d %s", code, out)
	}
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	for _, path := range []string{"/releases/v1.0/assets/nuevo.bin", "/releases/v1.0/assets/app.bin?replace=true"} {
		authz.WatchDiskFile(flag) // con sitio al empezar
		req := httptest.NewRequest("POST", base+path, &fillsDisk{t: t, flag: flag})
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", bin)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "disk_full") {
			t.Fatalf("%s con el disco llenándose: %d %s", path, w.Code, w.Body.String())
		}
		if err := os.Remove(flag); err != nil {
			t.Fatal(err)
		}
	}
	authz.WatchDiskFile(flag)
	code, o, _, _ := f.get(base+"/releases/v1.0", tok)
	assets, _ := o["assets"].([]any)
	if code != 200 || len(assets) != 1 || assets[0].(map[string]any)["size"] != float64(len("el que estaba")) {
		t.Fatalf("tras el corte solo está el anterior: %d %v", code, o)
	}
	if code, out := f.sendFile("POST", base+"/releases/v1.0/assets/nuevo.bin", tok, bin, "ya hay sitio"); code != 201 {
		t.Fatalf("al bajar el disco vuelve: %d %s", code, out)
	}
}
