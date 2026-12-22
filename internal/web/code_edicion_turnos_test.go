package web

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

func comoPersona(id uuid.UUID) context.Context {
	return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
}

type plazos struct {
	*httptest.ResponseRecorder
	puestos []time.Time
}

func (p *plazos) SetReadDeadline(t time.Time) error {
	p.puestos = append(p.puestos, t)
	return nil
}

// Ataque: cuatro envíos grandes que no terminan de llegar, desde dos cuentas, dejaban sin guardar a todo el mundo.
func TestSlowEditorBodiesDoNotHoldWorkTurns(t *testing.T) {
	var e edicionEstado
	e.limiters()
	e.reading, e.big = tope.New(32, 1, 50*time.Millisecond), tope.New(4, 1, 50*time.Millisecond)

	var lentos []*io.PipeWriter
	llegados := make(chan struct{}, 4)
	personas := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	for _, who := range personas {
		pr, pw := io.Pipe()
		lentos = append(lentos, pw)
		go func() {
			_, release, err := e.takeBig(comoPersona(who), httptest.NewRecorder(), pr)
			if err == nil {
				release()
			}
			llegados <- struct{}{}
		}()
		if _, err := pw.Write([]byte("contenido=")); err != nil { // vuelve cuando el servidor ya está leyendo
			t.Fatal(err)
		}
	}
	defer func() {
		for _, pw := range lentos {
			_ = pw.Close()
			<-llegados
		}
	}()

	// Un turno por persona: otro envío grande de quien ya tiene uno no entra.
	if _, _, err := e.takeBig(comoPersona(personas[0]), httptest.NewRecorder(), strings.NewReader("a=1")); !errors.Is(err, errEditBusy) {
		t.Errorf("segundo envío de la misma persona: %v", err)
	}
	// Los demás siguen guardando: los lentos no ocupan turnos de trabajo.
	w := &plazos{ResponseRecorder: httptest.NewRecorder()}
	body, release, err := e.takeBig(comoPersona(uuid.New()), w, strings.NewReader("contenido=hola"))
	if err != nil {
		t.Fatalf("otra persona: %v", err)
	}
	defer release()
	if b, _ := io.ReadAll(body); string(b) != "contenido=hola" {
		t.Errorf("cuerpo: %q", b)
	}
	// Se lee con plazo (ritmo mínimo) y al terminar se quita.
	if n := len(w.puestos); n < 2 || w.puestos[0].IsZero() || !w.puestos[n-1].IsZero() {
		t.Errorf("plazos de lectura: %v", w.puestos)
	}
}
