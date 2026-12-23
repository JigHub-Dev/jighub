package proposals_test

import (
	"errors"
	"slices"
	"testing"

	"jighub/internal/escritura" // le pone el freno de claves a este paquete
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Sobre el tronco, una sugerencia con una clave no llega a `land` sin confirmar su ruta.
func TestUnaSugerenciaConUnaClaveNoEntraAlTronco(t *testing.T) {
	ctx, svc, p, fj, _, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	sg := proposals.Suggestion{Path: "README.md", At: 1, Line: 1, Original: "# app", Lines: []string{"clave = " + "AKIA" + "Q7RXM2PL9KD4WZTN"}, By: "mara"}
	_, err := svc.ApplySuggestionToChange(ctx, p, carmen, sg)
	var no *escritura.Refusal
	if !errors.As(err, &no) || no.Code != "possible_secret" || !slices.Equal(no.Paths, []string{"README.md"}) || len(fj.lands) != 0 {
		t.Fatalf("sin confirmar: %v", err)
	}
	if _, err := svc.ApplySuggestionToChange(proposals.WithSecretsAllowed(ctx, []string{"README.md"}), p, carmen, sg); err != nil || len(fj.lands) != 1 {
		t.Fatalf("confirmada: %v", err)
	}
}
