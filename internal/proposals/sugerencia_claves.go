package proposals

// El freno de claves de las sugerencias: lo que aplicarlas traería de nuevo al archivo pide la misma confirmación que escribirlo.

import "context"

// SecretEdit es un archivo como está y como quedaría.
type SecretEdit struct {
	Path     string
	Old, New []byte
}

// SecretsBrake es el freno, con la regla y la negativa de internal/escritura, que importa este paquete y lo pone al cargarse:
// nil si no hay nada que confirmar. allowed son las rutas confirmadas.
var SecretsBrake func(edits []SecretEdit, allowed []string) error

type allowedKey struct{}

// WithSecretsAllowed lleva hasta ApplySuggestion y ApplySuggestionToChange las rutas que quien aplica confirmó sin claves.
func WithSecretsAllowed(ctx context.Context, paths []string) context.Context {
	return context.WithValue(ctx, allowedKey{}, paths)
}

func brakeSecrets(ctx context.Context, edits []SecretEdit) error {
	if SecretsBrake == nil {
		return nil
	}
	allowed, _ := ctx.Value(allowedKey{}).([]string)
	return SecretsBrake(edits, allowed)
}
