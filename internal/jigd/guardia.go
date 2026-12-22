package jigd

import "context"

// CodeSecretHeld es una negativa de jighub, no de jig: el proyecto retiene los cambios con claves (internal/claves).
const CodeSecretHeld = "SecretHeld"

// Guard revisa lo que jighub va a hacer entrar antes de pedírselo a jig: un error lo impide. Se pone en Client.Guard al arrancar.
type Guard interface {
	CheckLand(ctx context.Context, in LandInput) error
	CheckGraft(ctx context.Context, in GraftInput) error
}
