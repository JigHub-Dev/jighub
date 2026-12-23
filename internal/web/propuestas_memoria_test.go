package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// writes avisa de cada escritura: es el momento en que un cliente lento la retendría.
type writes struct {
	*httptest.ResponseRecorder
	during func()
}

func (w writes) Write(b []byte) (int, error) {
	w.during()
	return w.ResponseRecorder.Write(b)
}

// Mientras se envía un diff grande, lo que costó armarlo ya está suelto.
func TestBuiltJSONYieldsBeforeWriting(t *testing.T) {
	person := func() context.Context {
		id := uuid.New()
		return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
	}
	ctx, release, err := tope.Heavy.TryReserve(person(), tope.Heavy.Max())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w := writes{httptest.NewRecorder(), func() {
		_, other, err := tope.Heavy.TryReserve(person(), tope.Heavy.Total()/4)
		if err != nil {
			t.Errorf("se escribía con todo apartado: %v", err)
			return
		}
		other()
	}}
	(&Server{}).writeBuiltJSON(ctx, w, map[string]int{"a": 1})
	if got := w.Body.String(); got != "{\"a\":1}\n" {
		t.Fatalf("cuerpo %q", got)
	}
}

// Un «ocupado» al guardar devuelve el formulario con lo escrito, no una página de error.
func TestFormFailBusyKeepsWhatWasWritten(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/equipo/jig/propuestas", nil)
	vm := vbase.PropFormVM{Title: "Una guía", Body: "la descripción", Patch: "el parche pegado"}
	(&Server{}).formFail(w, r, vm, &tope.MemoryError{})
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	for _, typed := range []string{vm.Title, vm.Body, vm.Patch} {
		if !strings.Contains(w.Body.String(), typed) {
			t.Errorf("se perdió %q", typed)
		}
	}
}
