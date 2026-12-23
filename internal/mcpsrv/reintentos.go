package mcpsrv

// `idempotency_key`: un agente que repite una herramienta que crea tras un corte no duplica. Las que la admiten se registran con
// addCreate y su entrada lleva idemInput; la clave va como `Idempotency-Key` en los POST de esa llamada (la trata
// internal/api/idempotencia.go; en `commits`, commits.go).

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type idemInput struct {
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"reintenta con la misma y no se duplica"`
}

func (i idemInput) idempotencyKey() string { return i.IdempotencyKey }

type idemCtxKey struct{}

// idemCall es la clave de una llamada y si la API contestó con lo guardado de la primera vez.
type idemCall struct {
	key      string
	replayed bool
}

// addCreate es add para una herramienta que crea y admite idempotency_key.
func addCreate[In interface{ idempotencyKey() string }](srv *mcp.Server, name, title, desc string, run func(context.Context, In) (string, error)) {
	add(srv, name, title, desc, false, func(ctx context.Context, in In) (string, error) {
		key := strings.TrimSpace(in.idempotencyKey())
		if key == "" {
			return run(ctx, in)
		}
		call := &idemCall{key: key}
		out, err := run(context.WithValue(ctx, idemCtxKey{}, call), in)
		if err == nil && call.replayed {
			out = "Repetida: ya se había hecho con esa idempotency_key y no se hizo otra vez.\n" + out
		}
		return out, err
	})
}
