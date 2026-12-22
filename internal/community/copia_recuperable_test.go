package community

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

type copiaFalsa struct {
	Copier
	info jigd.Info
}

func (c copiaFalsa) ProjectInfo(context.Context, string) (jigd.Info, error) { return c.info, nil }

// Ataque: recuperar como «mi derivado a medias» una copia en la que otro ya trabajó.
func TestAtaqueRecuperarUnaCopiaYaTrabajada(t *testing.T) {
	info := jigd.Info{Tip: 3, Origin: &jigd.CopyOrigin{Project: "origen", CutTx: 3}}
	if _, ok := copyOf(context.Background(), copiaFalsa{info: info}, "mio", "origen"); !ok {
		t.Fatal("una copia intacta se recupera")
	}
	info.Tip = 4
	if _, ok := copyOf(context.Background(), copiaFalsa{info: info}, "mio", "origen"); ok {
		t.Fatal("con cambios encima del corte no se recupera")
	}
}
