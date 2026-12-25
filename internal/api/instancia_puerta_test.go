package api

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Lo de la instalación entera pide un token sin lista de proyectos, venga la lista de donde venga.
func TestInstanceOwnerWantsATokenWithoutProjectList(t *testing.T) {
	one := map[uuid.UUID]bool{uuid.New(): true}
	for name, token := range map[string]*authz.TokenScope{
		"proyectos": {ProjectIDs: one},
		"techo":     {Ceilings: map[uuid.UUID]authz.Ceiling{uuid.New(): {Projects: one}}},
	} {
		c := caller{actor: authz.Actor{ID: uuid.New(), Kind: "person", Admin: true, Token: token}}
		// La lista se mira antes que el permiso: sin ella, un API vacío no llegaría a contestar.
		if (&API{}).instanceOwner(context.Background(), c) {
			t.Errorf("%s: pasó", name)
		}
	}
}
