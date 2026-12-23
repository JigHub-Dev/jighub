package mcpsrv

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/tokens"
)

type waitAnswer struct {
	status int
	retry  string
	body   string
}

// waitFake es una API de mentira que contesta, por ruta, una respuesta tras otra (la última se repite), y un reloj que solo
// avanza con las pausas.
type waitFake struct {
	answers map[string][]waitAnswer
	asked   []string
	naps    []time.Duration
	at      time.Time
}

func newWaitFake(answers map[string][]waitAnswer) (*waitFake, *session) {
	f := &waitFake{answers: answers, at: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/a/b")
		if path != "/what-can-i-do" { // la mirada de si está archivado no cuenta entre las consultas
			f.asked = append(f.asked, r.Method+" "+path)
		}
		list := f.answers[path]
		if len(list) == 0 {
			list = []waitAnswer{{status: http.StatusNotFound, body: `{"error":{"code":"not_found","message":"No existe."}}`}}
		}
		a := list[0]
		if len(list) > 1 {
			f.answers[path] = list[1:]
		}
		w.Header().Set("Content-Type", "application/json")
		if a.retry != "" {
			w.Header().Set("Retry-After", a.retry)
		}
		if a.status != 0 {
			w.WriteHeader(a.status)
		}
		_, _ = io.WriteString(w, a.body)
	})
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: context.Background()}
	s.c.pr.Actor.ID = uuid.New()
	s.d.clock = func() time.Time { return f.at }
	s.d.pause = func(_ context.Context, d time.Duration) error {
		f.naps = append(f.naps, d)
		f.at = f.at.Add(d)
		return nil
	}
	return f, s
}

func oks(bodies ...string) []waitAnswer {
	var out []waitAnswer
	for _, b := range bodies {
		out = append(out, waitAnswer{body: b})
	}
	return out
}

func waitSays(t *testing.T, s *session, in waitForInput, want ...string) string {
	t.Helper()
	in.Project = "a/b"
	got, err := s.waitFor(context.Background(), in)
	if err != nil {
		t.Fatalf("%+v: %v", in, err)
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("falta %q en:\n%s", w, got)
		}
	}
	return got
}

func checkNaps(t *testing.T, f *waitFake, want ...time.Duration) {
	t.Helper()
	if !slices.Equal(f.naps, want) {
		t.Errorf("pausas %v; se esperaban %v", f.naps, want)
	}
}

const (
	checkPending = `{"data":[{"name":"ci","state":"pending"}]}`
	checkPassed  = `{"data":[{"name":"ci","state":"success"}]}`
)

func TestEsperarCambio(t *testing.T) {
	f, s := newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(`{"data":[]}`, checkPending, checkPassed)})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Cumplido")
	checkNaps(t, f, 20*time.Second, 20*time.Second)

	f, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(checkPending)})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Todavía no: falta que acaben 1 comprobaciones", "pendiente · ci")
	checkNaps(t, f, 20*time.Second, 20*time.Second, 10*time.Second)
	if len(f.asked) != 3 {
		t.Errorf("consultas: %v", f.asked)
	}

	f, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(`{"data":[{"name":"ci","state":"error"}]}`)})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "No se cumplirá: fallan 1 comprobaciones", "error · ci")
	checkNaps(t, f)

	f, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(checkPending)})
	waitSays(t, s, waitForInput{For: "change", Change: 3, MaxSeconds: 5}, "Todavía no")
	checkNaps(t, f, 5*time.Second)

	f, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(checkPending)})
	waitSays(t, s, waitForInput{For: "change", Change: 3, MaxSeconds: 3600}, "Todavía no")
	checkNaps(t, f, 20*time.Second, 20*time.Second, 10*time.Second)
}

func TestEsperarRevision(t *testing.T) {
	agent := `{"data":[{"state":"ok","reviewer":"bot","kind":"agent"}]}`
	_, s := newWaitFake(map[string][]waitAnswer{"/changes/3/reviews": oks(agent)})
	waitSays(t, s, waitForInput{For: "review", Change: 3}, "Cumplido")
	waitSays(t, s, waitForInput{For: "review", Change: 3, FromPerson: true}, "Todavía no: falta el visto bueno de una persona")

	_, s = newWaitFake(map[string][]waitAnswer{"/changes/3/reviews": oks(`{"data":[{"state":"ok","reviewer":"ana","kind":"user"},{"state":"concern","reviewer":"leo","kind":"user","open":true}]}`)})
	waitSays(t, s, waitForInput{For: "review", Change: 3}, "No se cumplirá: hay 1 reparos abiertos", "@leo")
}

func TestEsperarTurnoYRespuesta(t *testing.T) {
	f, s := newWaitFake(map[string][]waitAnswer{"/land-status": oks(`{"can_land":false,"reasons":[{"reason":"Fuera de horario."}]}`, `{"can_land":true}`)})
	waitSays(t, s, waitForInput{For: "turn"}, "Todavía no: falta poder entrar cambios", "Fuera de horario.")
	checkNaps(t, f, 50*time.Second) // una consulta por minuto como mucho
	waitSays(t, s, waitForInput{For: "turn"}, "Cumplido")

	f, s = newWaitFake(map[string][]waitAnswer{"/land-status": oks(`{"can_land":false,"waiting_wont_help":true}`)})
	waitSays(t, s, waitForInput{For: "turn"}, "No se cumplirá: esperar no lo arregla")
	checkNaps(t, f)

	id := "00000000-0000-0000-0000-000000000001"
	f, s = newWaitFake(map[string][]waitAnswer{"/questions/" + id: oks(`{"state":"waiting","retry_after_seconds":60}`, `{"state":"answered","answer":"la segunda","answered_by":"ana"}`)})
	waitSays(t, s, waitForInput{For: "answer", ID: id}, "Todavía no", "Basta con volver dentro de 10 s")
	checkNaps(t, f, 50*time.Second)
	waitSays(t, s, waitForInput{For: "answer", ID: id}, "Cumplido: respondió @ana", "la segunda")

	_, s = newWaitFake(map[string][]waitAnswer{"/questions/" + id: oks(`{"state":"expired"}`)})
	waitSays(t, s, waitForInput{For: "answer", ID: id}, "No se cumplirá", "caducada")
}

func TestEsperarDiscusion(t *testing.T) {
	_, s := newWaitFake(map[string][]waitAnswer{"/discussions/4": oks(`{"number":4,"state":"abierta","comments":1}`)})
	waitSays(t, s, waitForInput{For: "discussion", Number: 4, MaxSeconds: 1}, "Todavía no: falta un comentario nuevo", "since=c1")
	_, s = newWaitFake(map[string][]waitAnswer{"/discussions/4": oks(`{"number":4,"state":"abierta","comments":2}`)})
	waitSays(t, s, waitForInput{For: "discussion", Number: 4, Since: "c1"}, "Cumplido: hay 1 comentarios nuevos")
	if _, err := s.waitFor(context.Background(), waitForInput{Project: "a/b", For: "discussion", Number: 4, Since: "1"}); err == nil {
		t.Error("aceptó un since que no dio")
	}
}

func TestEsperarPropuesta(t *testing.T) {
	open := `{"number":2,"state":"open","version":1,"checks":[{"name":"ci","state":"pending"}]}`
	green := `{"number":2,"state":"open","version":1,"checks":[{"name":"ci","state":"pass"}]}`
	notYet := `{"items":[{"key":"checks","state":"pending","title":"Comprobaciones"}]}`
	all := `{"items":[{"key":"checks","state":"done","title":"Comprobaciones"}]}`
	old := `{"verdicts":[{"reviewer":{"handle":"ana"},"version":1,"verdict":"comment","at":"2026-12-22T09:00:00Z"}]}`
	f, s := newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(open, green), "/proposals/2/missing": oks(notYet, all), "/proposals/2/verdicts": oks(old)})
	waitSays(t, s, waitForInput{For: "proposal", Number: 2}, "Cumplido: la propuesta se puede unir")
	checkNaps(t, f, 30*time.Second)

	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(open), "/proposals/2/missing": oks(notYet), "/proposals/2/verdicts": oks(old)})
	got := waitSays(t, s, waitForInput{For: "proposal", Number: 2, MaxSeconds: 1}, "Todavía no", "since=v1.c0.r")
	_, since, _ := strings.Cut(got, "since=")
	since = since[:strings.Index(since, ".\n")]

	// Lo que ya había no es novedad en la llamada siguiente; lo que llegó después, sí.
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Since: since, MaxSeconds: 1}, "Todavía no", "since="+since)
	newer := `{"verdicts":[{"reviewer":{"handle":"leo"},"version":1,"verdict":"approve","at":"2026-12-22T09:30:00Z"}]}`
	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(open), "/proposals/2/missing": oks(notYet), "/proposals/2/verdicts": oks(newer)})
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Since: since}, "No se cumplirá: hay novedades", "@leo da el visto bueno")
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Since: since, Comment: true}, "Cumplido: llegaron novedades")

	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(strings.Replace(open, `"version":1`, `"version":2`, 1))})
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Since: since}, "No se cumplirá: subieron la versión 2")
}

func TestEsperarPropuestaQueNoAvanzaSola(t *testing.T) {
	notYet := `{"items":[{"key":"merger","state":"missing","title":"La tiene que unir otra persona"}]}`
	none := `{"verdicts":[]}`
	outside := `{"number":2,"state":"open","version":1,"awaits_run_approval":true,"checks":[{"name":"verde","state":"pending"}]}`
	_, s := newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(outside), "/proposals/2/missing": oks(notYet), "/proposals/2/verdicts": oks(none)})
	waitSays(t, s, waitForInput{For: "proposal", Number: 2}, "No se cumplirá", "until=tests")
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Until: "tests", MaxSeconds: 1}, "Todavía no: falta que una persona apruebe")

	_, s = newWaitFake(map[string][]waitAnswer{"/proposals/2": oks(outside), "/proposals/2/dependencies": oks(`{"depends_on":[{"number":1,"state":"closed"}]}`)})
	waitSays(t, s, waitForInput{For: "proposal", Number: 2, Until: "dependencies"}, "No se cumplirá: #1, de la que depende, se cerró sin entrar")
}

func TestEsperarRespetaElCupoYLosFallos(t *testing.T) {
	busy := waitAnswer{status: http.StatusTooManyRequests, retry: "30", body: `{"error":{"code":"org_rate_limited","message":"Límite."}}`}
	f, s := newWaitFake(map[string][]waitAnswer{"/changes/3/checks": {busy}})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Todavía no", "No vuelvas a llamar antes de 10 s")
	checkNaps(t, f, 30*time.Second, 20*time.Second)
	if len(f.asked) != 2 {
		t.Errorf("insistió: %v", f.asked)
	}

	broken := waitAnswer{status: http.StatusBadGateway, body: `{"error":{"code":"server_error","message":"Roto."}}`}
	f, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": {broken}})
	if _, err := s.waitFor(context.Background(), waitForInput{Project: "a/b", For: "change", Change: 3}); err == nil || !strings.Contains(err.Error(), "Roto.") {
		t.Errorf("tres fallos seguidos: %v", err)
	}
	checkNaps(t, f, 20*time.Second, 20*time.Second)

	f, s = newWaitFake(nil)
	if _, err := s.waitFor(context.Background(), waitForInput{Project: "a/b", For: "change", Change: 3}); err == nil || !strings.Contains(err.Error(), "No se cumplirá esperando: No existe.") {
		t.Errorf("un 404: %v", err)
	}
	checkNaps(t, f)
}

func TestEsperarConTopeCancelacionYApagado(t *testing.T) {
	f, s := newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(checkPending)})
	var leaves []func()
	for range waitsPerAccount {
		leave, ok := waiting.enter(s.c.pr.Actor.ID)
		if !ok {
			t.Fatal("no cupo antes del tope")
		}
		leaves = append(leaves, leave)
	}
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Todavía no", "demasiadas esperas a la vez")
	checkNaps(t, f)
	for _, leave := range leaves {
		leave()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.d.pause = func(pctx context.Context, _ time.Duration) error {
		cancel()
		<-pctx.Done()
		return pctx.Err()
	}
	if _, err := s.waitFor(ctx, waitForInput{Project: "a/b", For: "change", Change: 3}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelada: %v", err)
	}

	stopping, stop := context.WithCancel(context.Background())
	stop()
	s.d.Stopping = stopping
	s.d.pause = sleepContext
	s.d.clock = nil
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Todavía no", "jighub se está reiniciando")
}
