package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/sobrecarga"
)

const frenoRoute = "GET /api/v1/search/code"

func frenoApretado(t *testing.T, c sobrecarga.Config) {
	t.Helper()
	sobrecarga.Code.Configure(c)
	t.Cleanup(func() { sobrecarga.Code.Configure(sobrecarga.Config{}) })
}

// pide arma una petición de quien, con su credencial, y la atiende con h; devuelve la respuesta ya escrita.
func pide(ctx context.Context, h handler, quien uuid.UUID, credencial, url string) *httptest.ResponseRecorder {
	actor := authz.Actor{ID: quien}
	r := httptest.NewRequest(http.MethodGet, url, nil).WithContext(authz.WithActor(ctx, func() authz.Actor { return actor }))
	r.Header.Set("Authorization", "Bearer "+credencial)
	r.Pattern = frenoRoute
	rec := httptest.NewRecorder()
	b := &bufWriter{w: rec, h: rec.Header()}
	defer b.release()
	h(b, r, caller{actor: actor})
	b.flush(rec, r)
	return rec
}

func TestLasRutasDelFrenoExisten(t *testing.T) {
	known := map[string]bool{}
	for _, p := range rutasMontadas() {
		known[p] = true
	}
	for p := range codeRoutes {
		if !known[p] {
			t.Errorf("%s está en codeRoutes y no es una ruta de la API", p)
		}
	}
}

// rutasMontadas registra las rutas de todos los módulos, como el servidor: las tablas nombran rutas de varios.
func rutasMontadas() []string {
	a := New(Deps{})
	v := reflect.ValueOf(a)
	for i := range v.NumMethod() {
		if m := v.Method(i); strings.HasPrefix(v.Type().Method(i).Name, "Set") && m.Type().NumIn() == 1 {
			m.Call([]reflect.Value{reflect.Zero(m.Type().In(0))})
		}
	}
	return a.Routes()
}

func TestLaClaveNoSeComparteEntreCredenciales(t *testing.T) {
	ana := uuid.New()
	clave := func(quien uuid.UUID, credencial, url string, cambia func(*http.Request)) string {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.Header.Set("Authorization", "Bearer "+credencial)
		if cambia != nil {
			cambia(r)
		}
		return flightKey(r, caller{actor: authz.Actor{ID: quien}, ip: "192.0.2.1"})
	}
	base := clave(ana, "uno", "/api/v1/search/code?q=x", nil)
	if base != clave(ana, "uno", "/api/v1/search/code?q=x", func(r *http.Request) { r.Header.Set("X-Request-Id", "otro") }) {
		t.Error("el identificador de la petición no cambia la respuesta")
	}
	for nombre, otra := range map[string]string{
		"otro token":  clave(ana, "dos", "/api/v1/search/code?q=x", nil),
		"otra cuenta": clave(uuid.New(), "uno", "/api/v1/search/code?q=x", nil),
		"otra página": clave(ana, "uno", "/api/v1/search/code?q=x&page=2", nil),
		"otra cabecera": clave(ana, "uno", "/api/v1/search/code?q=x", func(r *http.Request) {
			r.Header.Set("Accept", "text/plain")
		}),
	} {
		if otra == base {
			t.Errorf("%s: misma clave", nombre)
		}
	}
}

func TestPeticionesIdenticasSeHacenUnaVez(t *testing.T) {
	frenoApretado(t, sobrecarga.Config{Jobs: 4, PerAccount: 4})
	ana := uuid.New()
	var veces atomic.Int32
	sigue := make(chan struct{})
	h := (&API{}).braked(func(w http.ResponseWriter, _ *http.Request, _ caller) {
		veces.Add(1)
		<-sigue
		w.Header().Set("X-Prueba", "si")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	got := make(chan *httptest.ResponseRecorder, 2)
	go func() { got <- pide(context.Background(), h, ana, "uno", "/api/v1/search/code?q=x") }()
	for veces.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	go func() { got <- pide(context.Background(), h, ana, "uno", "/api/v1/search/code?q=x") }()
	for sobrecarga.Code.Following() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(sigue)
	for range 2 {
		rec := <-got
		if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` || rec.Header().Get("X-Prueba") != "si" || rec.Header().Get("ETag") == "" {
			t.Errorf("respuesta %d %q %v", rec.Code, rec.Body.String(), rec.Header())
		}
	}
	if veces.Load() != 1 {
		t.Errorf("la ruta corrió %d veces", veces.Load())
	}
}

func TestSinSitioContesta429ConRetryAfter(t *testing.T) {
	frenoApretado(t, sobrecarga.Config{Jobs: 4, PerAccount: 1, Wait: 10 * time.Millisecond})
	ana := uuid.New()
	_, suelta, err := sobrecarga.Code.Enter(authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: ana} }))
	if err != nil {
		t.Fatal(err)
	}
	h := (&API{}).braked(func(w http.ResponseWriter, _ *http.Request, _ caller) { _, _ = w.Write([]byte(`{}`)) })
	rec := pide(context.Background(), h, ana, "uno", "/api/v1/search/code?q=x")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" ||
		!strings.Contains(rec.Body.String(), "concurrent_code_queries") || !strings.Contains(rec.Body.String(), "lanza menos a la vez") {
		t.Errorf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	// Una petición cancelada en la cola no se queda con nada.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pide(ctx, h, ana, "uno", "/api/v1/search/code?q=y")
	suelta()
	if rec := pide(context.Background(), h, ana, "uno", "/api/v1/search/code?q=x"); rec.Code != http.StatusOK {
		t.Errorf("con sitio: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasadoElPlazoSeDiceYNoSeComparte(t *testing.T) {
	frenoApretado(t, sobrecarga.Config{Jobs: 2, PerAccount: 2, Timeout: 20 * time.Millisecond})
	ana := uuid.New()
	h := (&API{}).braked(func(w http.ResponseWriter, r *http.Request, _ caller) {
		<-r.Context().Done()
		fail(w, http.StatusBadGateway, "jig_error", "jig no contestó.")
	})
	rec := pide(context.Background(), h, ana, "uno", "/api/v1/search/code?q=x")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" || !strings.Contains(rec.Body.String(), "Estréchala") {
		t.Errorf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
}

// Una ruta que no es de Código pasa como estaba, aunque el freno esté lleno.
func TestLasDemasRutasNoPasanPorElFreno(t *testing.T) {
	frenoApretado(t, sobrecarga.Config{Jobs: 1, PerAccount: 1, Wait: time.Millisecond})
	ana := uuid.New()
	_, suelta, err := sobrecarga.Code.Enter(authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: ana} }))
	if err != nil {
		t.Fatal(err)
	}
	defer suelta()
	corrio := false
	h := (&API{}).braked(func(http.ResponseWriter, *http.Request, caller) { corrio = true })
	r := httptest.NewRequest(http.MethodGet, "/api/v1/user", nil)
	r.Pattern = "GET /api/v1/user"
	h(&bufWriter{h: http.Header{}}, r, caller{actor: authz.Actor{ID: ana}})
	if !corrio {
		t.Error("la ruta barata no corrió")
	}
}
