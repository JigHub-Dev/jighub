package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

const trunkBase = "/api/v1/projects/acme/abierto"

// Las lecturas grandes apartan memoria: sin sitio son un 503 con Retry-After, también para quien mira sin sesión.
func TestLecturasGrandesSinSitio(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	total := tope.Heavy.Total()
	tope.Heavy.SetTotal(tope.MinTotal) // 144 MiB para las peticiones, 64 por cuenta
	t.Cleanup(func() { tope.Heavy.SetTotal(total) })
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond)) // sin sitio se contesta igual, sin la cola de verdad
	var held []func()
	for _, n := range []int64{64 << 20, 64 << 20, 16 << 20} {
		who := authz.Actor{ID: uuid.New()}
		_, release, err := tope.Heavy.Reserve(authz.WithActor(context.Background(), func() authz.Actor { return who }), n)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, release)
	}
	paths := []string{"/changes/2/diff", "/changes/2/diff?stat=true", "/compare?from=1&to=2", "/file?path=main.go", "/blame?path=main.go", "/tree"}
	for _, p := range paths {
		code, obj, _, h := f.get(trunkBase+p, "")
		if code != http.StatusServiceUnavailable || errCode(obj) != "server_busy" || h.Get("Retry-After") == "" || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s sin sitio: %d %v %v", p, code, obj, h)
		}
	}
	for _, release := range held {
		release()
	}
	for _, p := range paths {
		if code, obj, _, _ := f.get(trunkBase+p, ""); code != http.StatusOK {
			t.Errorf("%s con sitio: %d %v", p, code, obj)
		}
	}
}

// slowReader no recibe nada hasta que se le deja.
type slowReader struct {
	*httptest.ResponseRecorder
	writing, resume chan struct{}
}

func (s *slowReader) Write(b []byte) (int, error) {
	close(s.writing)
	<-s.resume
	return s.ResponseRecorder.Write(b)
}

// keptAnswer es quien sigue usando la respuesta después de escrita, como la grabadora de /mcp.
type keptAnswer struct {
	*httptest.ResponseRecorder
	release func()
}

func (k *keptAnswer) Keep(release func()) { k.release = release }

// Lo apartado sigue contando mientras la respuesta sale, y con la grabadora de /mcp hasta que ella lo suelta.
func TestLaReservaDuraHastaQueSaleLaRespuesta(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	req := func() *http.Request { return httptest.NewRequest("GET", trunkBase+"/changes/2/diff", nil) }
	before := tope.Heavy.Used()

	slow := &slowReader{ResponseRecorder: httptest.NewRecorder(), writing: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.h.ServeHTTP(slow, req())
	}()
	<-slow.writing
	if used := tope.Heavy.Used(); used <= before {
		t.Errorf("escribiendo, apartado %d (antes %d)", used, before)
	}
	close(slow.resume)
	<-done
	if used := tope.Heavy.Used(); slow.Code != http.StatusOK || used != before {
		t.Fatalf("escrita: %d, apartado %d (antes %d)", slow.Code, used, before)
	}

	kept := &keptAnswer{ResponseRecorder: httptest.NewRecorder()}
	f.h.ServeHTTP(kept, req())
	if used := tope.Heavy.Used(); kept.release == nil || used <= before {
		t.Fatalf("con quien la guarda: %d, apartado %d (antes %d)", kept.Code, used, before)
	}
	kept.release()
	if used := tope.Heavy.Used(); used != before {
		t.Fatalf("suelta: apartado %d (antes %d)", used, before)
	}
}
