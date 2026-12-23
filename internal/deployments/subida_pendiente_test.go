package deployments_test

import (
	"testing"

	"jighub/internal/deployments"
)

// Lo que trae un pedido sin terminar se cuenta desde lo que el entorno tiene, no desde el principio del tronco.
func TestAntesDeUnPedidoSinTerminar(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1})
	ok := e.request(t, who(e.owner), "pruebas", 2)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), ok.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	open := e.request(t, who(e.owner), "pruebas", 4)
	before, err := e.svc.Before(e.ctx, e.p, open)
	if err != nil || before != 2 {
		t.Fatalf("antes del pedido abierto: @%d %v", before, err)
	}
}
