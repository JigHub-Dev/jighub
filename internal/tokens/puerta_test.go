package tokens

import (
	"context"
	"errors"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestPuedeEntrar(t *testing.T) {
	pasa := func(context.Context, authz.Actor, store.Project, time.Time) (*Veto, error) { return nil, nil }
	cierra := func(context.Context, authz.Actor, store.Project, time.Time) (*Veto, error) {
		return &Veto{Motivo: "fuera de horario"}, nil
	}
	falla := func(context.Context, authz.Actor, store.Project, time.Time) (*Veto, error) {
		return nil, errors.New("sin base")
	}

	for _, c := range []struct {
		nombre  string
		frenos  []Freno
		cerrado bool
	}{
		{"sin frenos", nil, false},
		{"ninguno se opone", []Freno{pasa, pasa}, false},
		{"uno se opone", []Freno{pasa, cierra}, true},
		{"uno no se puede comprobar", []Freno{falla}, true},
	} {
		e := &Exchanger{Frenos: c.frenos, now: time.Now}
		v := e.PuedeEntrar(context.Background(), authz.Actor{}, store.Project{})
		if (v != nil) != c.cerrado {
			t.Errorf("%s: veto = %+v", c.nombre, v)
		}
		if v != nil && v.Motivo == "" {
			t.Errorf("%s: un veto sin motivo", c.nombre)
		}
	}
}
