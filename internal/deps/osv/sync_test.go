package osv

// Nada de esto sale a internet: la «base de OSV» es un servidor de prueba.

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeOSV sirve lo que tenga puesto y apunta lo que le piden.
type fakeOSV struct {
	*httptest.Server
	mu    sync.Mutex
	body  []byte
	asked []string
}

func newFakeOSV(t *testing.T, body []byte) *fakeOSV {
	f := &fakeOSV{body: body}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.asked = append(f.asked, r.Method+" "+r.URL.RequestURI())
		_, _ = w.Write(f.body)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeOSV) set(body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body = body
}

func record(id, name, fixed string) string {
	return fmt.Sprintf(`{"id": %q, "modified": "2026-05-01T00:00:00Z", "summary": "fallo", "database_specific": {"severity": "HIGH"},
		"affected": [{"package": {"ecosystem": "npm", "name": %q}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": %q}]}]}]}`, id, name, fixed)
}

func TestSincronizaYSustituyeEntero(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	fake := newFakeOSV(t, zipOf(t, map[string]string{"a.json": record("GHSA-a", "uno", "1.2.0"), "b.json": record("GHSA-b", "dos", "2.0.0"),
		"../../fuera.json": record("GHSA-c", "uno", "1.1.0")}))
	s := NewSyncer(pool, Config{URL: fake.URL + "/", Dir: t.TempDir()})
	db := New(store.New(pool))

	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	if len(fake.asked) != 1 || fake.asked[0] != "GET /npm/all.zip" {
		t.Fatalf("se pidió %v", fake.asked)
	}
	uno, dos, otro := Ref{"uno", "1.0.0"}, Ref{"dos", "2.0.0"}, Ref{"nadie", "1.0.0"}
	got, err := db.Match(ctx, NPM, []Ref{uno, dos, otro, uno})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[uno]) != 2 || got[uno][0].ID != "GHSA-a" || got[uno][0].FixedIn != "1.2.0" || got[uno][0].Severity != "high" ||
		got[uno][0].URL != "https://osv.dev/vulnerability/GHSA-a" || got[uno][0].Modified.IsZero() {
		t.Fatalf("casado: %+v", got)
	}
	synced, err := db.Synced(ctx)
	if err != nil || synced[NPM].IsZero() || len(synced) != 1 {
		t.Fatalf("estado: %v %v", synced, err)
	}

	// Una descarga rota, vacía o ilegible no toca lo que había.
	for name, body := range map[string][]byte{"no es un zip": []byte("hola"), "vacío": zipOf(t, nil),
		"ilegible": zipOf(t, map[string]string{"a.json": "{"})} {
		fake.set(body)
		if err := s.Sync(ctx, NPM); err == nil {
			t.Errorf("%s: debía fallar", name)
		}
		if got, err := db.Match(ctx, NPM, []Ref{uno}); err != nil || len(got[uno]) != 2 {
			t.Errorf("%s: se perdió lo anterior: %+v %v", name, got, err)
		}
	}

	// La siguiente sustituye el ecosistema entero.
	fake.set(zipOf(t, map[string]string{"d.json": record("GHSA-d", "dos", "3.0.0")}))
	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	got, err = db.Match(ctx, NPM, []Ref{uno, dos})
	if err != nil || len(got[uno]) != 0 || len(got[dos]) != 1 || got[dos][0].ID != "GHSA-d" {
		t.Fatalf("tras sustituir: %+v %v", got, err)
	}

	// El tope de disco vale también para lo que se guarda.
	big := zipOf(t, map[string]string{"a.json": record("GHSA-a", "uno", "1.2.0")})
	if _, err := s.ingest(ctx, NPM, bytes.NewReader(big), int64(len(big)), 10); err == nil || !strings.Contains(err.Error(), "JIGHUB_OSV_MAX_MB") {
		t.Errorf("tope: %v", err)
	}
	if err := store.New(pool).SetOSVSync(ctx, store.SetOSVSyncParams{Ecosystem: Go, Entries: 1, Bytes: s.max}); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, NPM); err == nil || !strings.Contains(err.Error(), "ya llena el tope") {
		t.Errorf("con el tope lleno por otro ecosistema: %v", err)
	}
	if got, err := db.Match(ctx, NPM, []Ref{dos}); err != nil || len(got[dos]) != 1 {
		t.Errorf("tras el tope: %+v %v", got, err)
	}
}

// La base puede estar en otro disco: las tablas tienen un tope propio, medido en la base, y al pasarlo queda lo anterior.
func TestParaAlPasarElTopeDeLaBase(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	fake := newFakeOSV(t, zipOf(t, map[string]string{"a.json": record("GHSA-a", "uno", "1.2.0")}))
	s := NewSyncer(pool, Config{URL: fake.URL, Dir: t.TempDir()})
	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	s.dbMax = 1
	fake.set(zipOf(t, map[string]string{"d.json": record("GHSA-d", "dos", "3.0.0")}))
	if err := s.Sync(ctx, NPM); err == nil || !strings.Contains(err.Error(), "JIGHUB_OSV_DB_MAX_MB") {
		t.Fatalf("antes de descargar: %v", err)
	}
	if len(fake.asked) != 1 {
		t.Errorf("con el tope pasado no se descarga: %v", fake.asked)
	}
	big := zipOf(t, map[string]string{"d.json": record("GHSA-d", "dos", "3.0.0")})
	if _, err := s.ingest(ctx, NPM, bytes.NewReader(big), int64(len(big)), s.max); err == nil || !strings.Contains(err.Error(), "JIGHUB_OSV_DB_MAX_MB") {
		t.Fatalf("antes de la tanda: %v", err)
	}
	uno := Ref{"uno", "1.0.0"}
	if got, err := New(store.New(pool)).Match(ctx, NPM, []Ref{uno}); err != nil || len(got[uno]) != 1 {
		t.Errorf("se perdió lo anterior: %+v %v", got, err)
	}
}

func TestDescargaConTopes(t *testing.T) {
	ctx := context.Background()
	fake := newFakeOSV(t, bytes.Repeat([]byte("x"), 2000))
	s := NewSyncer(nil, Config{URL: fake.URL, MaxBytes: 1000, Dir: t.TempDir()})
	if _, _, err := s.download(ctx, Go); err == nil || !strings.Contains(err.Error(), "tope") {
		t.Errorf("sin tope: %v", err)
	}
}

func TestNoSigueRedireccionesAOtraMaquina(t *testing.T) {
	other := newFakeOSV(t, nil)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirect.Close()
	s := NewSyncer(nil, Config{URL: redirect.URL, Dir: t.TempDir()})
	if _, _, err := s.download(context.Background(), NPM); err == nil || len(other.asked) != 0 {
		t.Fatalf("siguió la redirección: %v %v", err, other.asked)
	}
}

func TestZipHostil(t *testing.T) {
	files := map[string]string{}
	for i := range 20 {
		files[fmt.Sprintf("%d.json", i)] = "{}"
	}
	many := zipOf(t, files)
	s := NewSyncer(nil, Config{})

	s.lim.entries = 10
	if _, err := s.openZip(bytes.NewReader(many), int64(len(many))); err == nil {
		t.Error("demasiadas entradas")
	}
	s.lim.entries, s.lim.dirBytes = 100, 500
	if _, err := s.openZip(bytes.NewReader(many), int64(len(many))); err == nil {
		t.Error("directorio demasiado grande")
	}
	s.lim.dirBytes = 1 << 20
	zr, err := s.openZip(bytes.NewReader(many), int64(len(many)))
	if err != nil || len(zr.File) != 20 {
		t.Fatalf("dentro de los topes: %v", err)
	}

	bomb := zipOf(t, map[string]string{"a.json": strings.Repeat(" ", 1<<20)})
	zr, err = s.openZip(bytes.NewReader(bomb), int64(len(bomb)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := readEntry(zr.File[0], &buf, 1024); err == nil || buf.Len() > 1025 {
		t.Errorf("entrada sin tope: %v, %d bytes", err, buf.Len())
	}
}

func TestSinDiscoLibreNoSeEscribeLaDescarga(t *testing.T) {
	fake := newFakeOSV(t, zipOf(t, map[string]string{"a.json": record("GHSA-a", "uno", "1.2.0")}))
	dir := t.TempDir()
	s := NewSyncer(nil, Config{URL: fake.URL, Dir: dir})
	s.free = func(string) (int64, error) { return minFree, nil } // cabe la reserva, no además la descarga
	if _, _, err := s.download(context.Background(), NPM); err == nil || !strings.Contains(err.Error(), "no hay disco") {
		t.Fatalf("sin sitio: %v", err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatalf("quedó algo en la carpeta: %v %v", left, err)
	}
	s.free = func(string) (int64, error) { return 2 * minFree, nil }
	f, _, err := s.download(context.Background(), NPM)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

func TestCuentaFirmasPartidasEntreLecturas(t *testing.T) {
	data := make([]byte, 200<<10)
	for _, at := range []int{0, 64<<10 - 2, 128<<10 - 3, len(data) - 4} {
		copy(data[at:], "PK\x01\x02")
	}
	if n, err := countEntries(bytes.NewReader(data), int64(len(data)), 100); err != nil || n != 4 {
		t.Fatalf("%d, %v", n, err)
	}
}

// Una descarga igual a la anterior no escribe filas; con cambios, solo las que cambian.
func TestSoloEscribeLoQueCambia(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	igual, cambia, sale := record("GHSA-a", "uno", "1.2.0"), record("GHSA-b", "dos", "2.0.0"), record("GHSA-c", "tres", "1.1.0")
	fake := newFakeOSV(t, zipOf(t, map[string]string{"a.json": igual, "b.json": cambia, "c.json": sale, "repetido.json": igual}))
	s := NewSyncer(pool, Config{URL: fake.URL, Dir: t.TempDir()})
	// una fila escrita (o bloqueada) cambia de xmin o xmax
	rows := func() map[string]string {
		t.Helper()
		r, err := pool.Query(ctx, `SELECT name, xmin::text || ' ' || xmax::text FROM osv_affected WHERE ecosystem = 'npm'`)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		out := map[string]string{}
		for r.Next() {
			var name, v string
			if err := r.Scan(&name, &v); err != nil {
				t.Fatal(err)
			}
			out[name] = v
		}
		return out
	}
	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	first := rows()
	if len(first) != 3 {
		t.Fatalf("filas = %v", first)
	}
	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	if again := rows(); !maps.Equal(first, again) {
		t.Errorf("la misma descarga escribió filas: antes %v, ahora %v", first, again)
	}
	fake.set(zipOf(t, map[string]string{"a.json": igual, "b.json": record("GHSA-b", "dos", "3.0.0"), "d.json": record("GHSA-d", "cuatro", "1.0.0")}))
	if err := s.Sync(ctx, NPM); err != nil {
		t.Fatal(err)
	}
	last := rows()
	if len(last) != 3 || last["uno"] != first["uno"] || last["dos"] == first["dos"] || last["cuatro"] == "" || last["tres"] != "" {
		t.Errorf("antes %v, después %v", first, last)
	}
	got, err := New(store.New(pool)).Match(ctx, NPM, []Ref{{"dos", "2.5.0"}})
	if err != nil {
		t.Fatal(err)
	}
	if v := got[Ref{"dos", "2.5.0"}]; len(v) != 1 || v[0].FixedIn != "3.0.0" {
		t.Errorf("la fila cambiada no quedó al día: %v", v)
	}
}
