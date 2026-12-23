package copiarajustes_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/copiarajustes"
	"jighub/internal/store"
)

// Los ajustes del enjambre solo los copia una persona con su sesión: a un agente, a un token y a un anónimo se les niega antes
// de leer nada (el servicio va vacío: cualquier lectura haría caer la prueba).
func TestCopiarElEnjambreSoloPersonas(t *testing.T) {
	s := &copiarajustes.Service{}
	for name, actor := range map[string]authz.Actor{
		"agente":  {ID: uuid.New(), Kind: "agent"},
		"token":   authz.Actor{ID: uuid.New(), Kind: "person"}.WithToken(authz.TokenScope{}),
		"anónimo": authz.Anonymous(),
	} {
		_, err := s.Pull(context.Background(), accounts.Caller{Actor: actor}, store.Organization{}, "destino", "origen", copiarajustes.SwarmKinds, true)
		if accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
}
