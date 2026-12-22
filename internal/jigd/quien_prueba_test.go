package jigd_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/rls"
)

// maquinas contesta lo que jighub sabría de las máquinas del proyecto, y apunta si se le preguntó viendo todo.
type maquinas struct {
	vista  bool
	err    error
	sinVer *bool
}

func (m maquinas) ProjectHasRecentRunner(ctx context.Context, _ uuid.UUID) (bool, error) {
	if m.sinVer != nil {
		*m.sinVer = !rls.From(ctx).Maintenance
	}
	return m.vista, m.err
}

func TestQuienPrueba(t *testing.T) {
	const sinNadie = `{"enabled":true,"mode":"idle","can_run":false,"untested":{"reason":"no_runner"}}`
	ninguna, vista := maquinas{}, maquinas{vista: true}
	for nombre, c := range map[string]struct {
		json string
		m    jigd.Maquinas
		want jigd.Pruebas
	}{
		"encendida y con quien pruebe":      {`{"enabled":true,"mode":"idle","can_run":true,"untested":null}`, ninguna, jigd.PruebasSolas},
		"sin máquina ninguna":               {sinNadie, ninguna, jigd.PruebasNadie},
		"máquina apagada esta noche":        {sinNadie, vista, jigd.PruebasAlConectar},
		"sin máquina y todo ya probado":     {`{"enabled":true,"mode":"continuous","can_run":false}`, ninguna, jigd.PruebasNadie},
		"apagada la verificación":           {`{"enabled":false,"mode":"off","can_run":true}`, vista, jigd.PruebasNadie},
		"a mano":                            {`{"enabled":true,"mode":"manual","can_run":true}`, ninguna, jigd.PruebasAMano},
		"a mano, máquina apagada":           {`{"enabled":true,"mode":"manual","can_run":false}`, vista, jigd.PruebasAMano},
		"a mano sin máquina":                {`{"enabled":true,"mode":"manual","can_run":false}`, ninguna, jigd.PruebasNadie},
		"registro ilegible":                 {sinNadie, maquinas{err: errors.New("sin base")}, jigd.PruebasNoSeSabe},
		"esperan aprobación":                {`{"enabled":true,"mode":"idle","untested":{"reason":"needs_run_approval"}}`, ninguna, jigd.PruebasSolas},
		"jigd sin máquinas prueba él mismo": {`{"enabled":true,"mode":"idle"}`, ninguna, jigd.PruebasSolas},
		"sin can_run pero nadie según jigd": {`{"enabled":true,"mode":"idle","untested":{"reason":"no_matching_runner"}}`, ninguna, jigd.PruebasNadie},
	} {
		var v jigd.VerifyStatus
		if err := json.Unmarshal([]byte(c.json), &v); err != nil {
			t.Fatal(err)
		}
		if got := jigd.QuienPrueba(context.Background(), v, nil, c.m, uuid.New()); got != c.want {
			t.Errorf("%s: %d, quería %d", nombre, got, c.want)
		}
	}
	yes, no := true, false
	ctx := context.Background()
	if got := jigd.QuienPrueba(ctx, jigd.VerifyStatus{Enabled: true, CanRun: &yes}, errors.New("sin respuesta"), vista, uuid.New()); got != jigd.PruebasNoSeSabe {
		t.Errorf("con error no se sabe: %d", got)
	}
	// Quien mira puede no ser de la organización: el registro no puede salir vacío por eso.
	sinVer := true
	jigd.QuienPrueba(ctx, jigd.VerifyStatus{Enabled: true, CanRun: &no}, nil, maquinas{sinVer: &sinVer}, uuid.New())
	if sinVer {
		t.Error("el registro se consultó sin poder ver la organización")
	}
}
