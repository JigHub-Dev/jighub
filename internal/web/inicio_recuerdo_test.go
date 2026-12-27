package web_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo que jig contestó de un proyecto se guarda mientras su diario no se mueva, y lo comparten las peticiones: quién puede verlo
// se sigue mirando en cada una.
func TestInicioNoEnsenaLoGuardadoAQuienNoEsDelProyecto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		switch {
		case op == "projects" && args["diaries"] == true:
			return map[string]any{"projects": []string{"jig"}, "diaries": map[string]any{"jig": map[string]any{"principal": map[string]any{"epoch": "a", "seq": 7}}}}, nil, true
		case op == "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "incident": map[string]any{"id": 1, "opened_ms": time.Now().Add(-time.Hour).UnixMilli(), "summary": "pieza-que-falla"}}, nil, true
		}
		return nil, nil, false
	}
	lastJigd.mu.Unlock()
	asked := func() int {
		lastJigd.mu.Lock()
		defer lastJigd.mu.Unlock()
		n := len(lastJigd.ops) - len(slices.DeleteFunc(slices.Clone(lastJigd.ops), func(op string) bool { return op == "verify_status" }))
		lastJigd.ops = nil
		return n
	}
	expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, "pieza-que-falla")
	asked()
	expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, "pieza-que-falla")
	if n := asked(); n != 0 {
		t.Fatalf("la segunda vez preguntó %d veces: no se está usando lo guardado y la prueba no dice nada", n)
	}

	nora, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	if got := expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK); strings.Contains(got, "pieza-que-falla") {
		t.Error("quien no es del proyecto ve lo que jig contestó para otra persona")
	}
}
