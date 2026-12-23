package mcpsrv

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/tokens"
)

func TestEsperarVerdeYRetenidoPorMCP(t *testing.T) {
	rojo := `{"enabled":true,"status":"red","green":{"tx":3},"incident":{"tests":["TestX"]}}`
	bien := `{"enabled":true,"status":"green","green":{"tx":8},"reverts":[{"tx":4,"revert_tx":6,"summary":"rompia"}]}`
	f, s := newWaitFake(map[string][]waitAnswer{"/verification": oks(rojo, bien)})
	waitSays(t, s, waitForInput{For: "green"}, "Cumplido: el tronco no está en rojo (verde hasta @8)")
	checkNaps(t, f, 20*time.Second)
	waitSays(t, s, waitForInput{For: "green", Change: 4}, "No se cumplirá: @4 se revirtió en @6", "rompia")
	waitSays(t, s, waitForInput{For: "green", Change: 7}, "Cumplido: el verificador dio por bueno @7")

	pending := `{"data":[{"id":"A1","state":"pending"}]}`
	_, s = newWaitFake(map[string][]waitAnswer{"/approvals": oks(pending, `{"data":[{"id":"A1","state":"landed","tx":9}]}`)})
	waitSays(t, s, waitForInput{For: "held", ID: "A1"}, "Cumplido: lo aprobaron y entró como @9")
	_, s = newWaitFake(map[string][]waitAnswer{"/approvals": oks(`{"data":[{"id":"A1","state":"rejected","decision":{"reason":"así no"}}]}`)})
	waitSays(t, s, waitForInput{For: "held", ID: "A1"}, "No se cumplirá: lo rechazaron", "así no")
}

func TestEsperarColaYPlanPorMCP(t *testing.T) {
	free := `{"data":[{"number":3,"title":"Arreglar","priority":"alta"}]}`
	f, s := newWaitFake(map[string][]waitAnswer{"/queue": oks(`{"data":[]}`, free)})
	waitSays(t, s, waitForInput{For: "queue"}, "Cumplido: hay 1 en la cola", "since=q:3", "#3 · alta · Arreglar")
	checkNaps(t, f, 20*time.Second)
	// La que ya se dijo no vuelve a cortar la espera: no se gira en bucle sobre una que no se pudo tomar.
	waitSays(t, s, waitForInput{For: "queue", Since: "q:3", MaxSeconds: 1}, "Todavía no", "since=q:3")

	before := `{"number":1,"total":2,"in_progress":1,"pending":1,"tasks":[{"number":2,"state":"in_progress"},{"number":3,"state":"pending"}]}`
	after := `{"number":1,"total":2,"done":1,"pending":1,"tasks":[{"number":2,"state":"done"},{"number":3,"state":"pending"}]}`
	_, s = newWaitFake(map[string][]waitAnswer{"/issues/1/plan": oks(before, after)})
	waitSays(t, s, waitForInput{For: "plan", Number: 1}, "Cumplido: el plan avanzó: #2 hecha", "since=t:2h")

	_, s = newWaitFake(nil)
	for _, in := range []waitForInput{{For: "held"}, {For: "plan"}, {For: "queue", Since: "e:1"}, {For: "plan", Number: 1, Since: "q:1"}} {
		in.Project = "a/b"
		if _, err := s.waitFor(context.Background(), in); err == nil {
			t.Errorf("%+v: se aceptó", in)
		}
	}
}

func TestEsperarSinAccesoYConElTokenRevocado(t *testing.T) {
	no := waitAnswer{status: http.StatusForbidden, body: `{"error":{"code":"forbidden","message":"Son de los miembros."}}`}
	for _, in := range []waitForInput{{For: "queue"}, {For: "held", ID: "A1"}, {For: "green"}, {For: "plan", Number: 1}} {
		f, s := newWaitFake(map[string][]waitAnswer{"/queue": {no}, "/approvals": {no}, "/verification": {no}, "/issues/1/plan": {no}})
		in.Project = "a/b"
		if _, err := s.waitFor(context.Background(), in); err == nil || !strings.Contains(err.Error(), "No se cumplirá esperando") {
			t.Errorf("%s sin acceso: %v", in.For, err)
		}
		checkNaps(t, f) // no se queda esperando
	}

	// Revocado durante la pausa: no se vuelve a leer ni se entrega nada.
	f, s := newWaitFake(map[string][]waitAnswer{"/queue": oks(`{"data":[]}`, `{"data":[{"number":3}]}`)})
	s.c.raw = newSecretToken("jh_agt_prueba")
	s.d.Authenticate = func(context.Context, string, string) (tokens.Principal, error) {
		return tokens.Principal{}, tokens.ErrInvalidToken
	}
	if got, err := s.waitFor(context.Background(), waitForInput{Project: "a/b", For: "queue"}); err == nil || !strings.Contains(err.Error(), "ya no vale") {
		t.Errorf("revocado: %q %v", got, err)
	}
	if len(f.asked) != 1 {
		t.Errorf("siguió leyendo: %v", f.asked)
	}
}

// Al acabar se dice por qué (reason=) y en un proyecto archivado no se espera lo que ya no puede pasar.
func TestEsperarDiceElMotivoYElArchivado(t *testing.T) {
	_, s := newWaitFake(map[string][]waitAnswer{"/changes/3/checks": oks(checkPassed)})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Cumplido", "reason=checks_passed")
	f, s := newWaitFake(map[string][]waitAnswer{"/issues/7": oks(`{"number":7,"state":"open"}`), "/what-can-i-do": oks(`{"archived":true}`)})
	waitSays(t, s, waitForInput{For: "issue", Number: 7}, "No se cumplirá: el proyecto está archivado", "reason=project_archived")
	checkNaps(t, f)
}
