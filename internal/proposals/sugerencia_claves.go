package proposals

// El freno de claves de las sugerencias, los parches y lo que se propone desde un derivado: lo que traerían de nuevo al archivo
// pide la misma confirmación que escribirlo.

import (
	"context"

	"jighub/internal/reglaclaves"
)

// SecretEdit es un archivo como está y como quedaría.
type SecretEdit struct {
	Path     string
	Old, New []byte
	Named    bool // llega con un nombre nuevo, que entonces también cuenta
}

// SecretsBrake es el freno, con la regla y la negativa de internal/escritura, que importa este paquete y lo pone al cargarse:
// nil si no hay nada que confirmar. allowed son las rutas confirmadas.
var SecretsBrake func(rule reglaclaves.Rule, edits []SecretEdit, allowed []string) error

type allowedKey struct{}

// WithSecretsAllowed lleva hasta el freno las rutas que quien aplica o propone confirmó sin claves.
func WithSecretsAllowed(ctx context.Context, paths []string) context.Context {
	return context.WithValue(ctx, allowedKey{}, paths)
}

func brakeSecrets(ctx context.Context, rule reglaclaves.Rule, edits []SecretEdit) error {
	if SecretsBrake == nil {
		return nil
	}
	allowed, _ := ctx.Value(allowedKey{}).([]string)
	return SecretsBrake(rule, edits, allowed)
}

// sourceEdits es lo que se traería de un derivado, para el freno: ya entró allí sin que jighub lo mirara. Los nombres que la
// regla frena los rechaza checkPaths, con su porqué.
func sourceEdits(rule reglaclaves.Rule, ts []target) []SecretEdit {
	var out []SecretEdit
	for _, t := range ts {
		if t.op != "delete" && !rule.Blocks(t.path) {
			out = append(out, SecretEdit{Path: t.path, Old: t.base, New: t.next, Named: !t.baseExists})
		}
	}
	return out
}
