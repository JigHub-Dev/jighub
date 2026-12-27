package issueimport

// Lo que GitHub solo entrega por GraphQL (hoy, las discusiones). Es el mismo cliente que la API REST: netguard, el token solo
// viaja al host de la base, respuestas acotadas y el mismo presupuesto de descarga. Comprobado contra la documentación oficial
// (docs.github.com/graphql): POST con `query` y `variables`, la dirección es https://api.github.com/graphql y, en GitHub
// Enterprise Server, https://HOSTNAME/api/graphql; el límite agotado llega como 200 con `errors` y X-RateLimit-Remaining 0.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"jighub/internal/textos"
)

// ErrDenied es «GraphQL no deja leer eso»: el token no tiene permiso o el servidor no lo ofrece. Reintentar no lo arregla.
var ErrDenied = errors.New("GitHub no dejó leer eso por GraphQL")

// graphqlURL sale de la base de la API REST: en Enterprise Server la REST es /api/v3 y GraphQL, /api/graphql.
func (g *GitHub) graphqlURL() string {
	if root, ok := strings.CutSuffix(g.Base, "/api/v3"); ok {
		return root + "/api/graphql"
	}
	return g.Base + "/graphql"
}

// GraphQL hace una consulta y decodifica `data` en out. Pide token (GitHub no admite consultas anónimas). Una respuesta que
// no cabe devuelve un error que es ErrLimit: quien pide puede repetir con páginas más pequeñas.
func (g *GitHub) GraphQL(ctx context.Context, query string, vars map[string]any, out any) error {
	payload, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, vars})
	if err != nil {
		return err
	}
	h, body, err := g.exchange(ctx, g.graphqlURL(), payload)
	if err != nil {
		var rl *RateLimitError
		if errors.As(err, &rl) {
			return err
		}
		if strings.Contains(err.Error(), "rate limit") { // un 403 de límite secundario sin Retry-After
			return g.rateLimit(g.Now().Add(time.Minute))
		}
		return err
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors Bounded[struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}] `json:"errors"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return g.unreadable(err)
	}
	if len(env.Errors) > 0 {
		e := env.Errors[0]
		// Se recorta después de quitar el token: cortado a la mitad no se reconocería.
		msg := Clip(scrub(e.Message, g.token), 200)
		spent := h.Get("X-RateLimit-Remaining") == "0"
		switch {
		case spent || e.Type == "RATE_LIMITED" || strings.Contains(e.Message, "rate limit"):
			reset := g.Now().Add(time.Minute)
			if v, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && spent {
				reset = time.Unix(v, 0)
			}
			if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
				reset = g.Now().Add(time.Duration(s) * time.Second)
			}
			return g.rateLimit(reset)
		case e.Type == "FORBIDDEN" || e.Type == "INSUFFICIENT_SCOPES" || e.Type == "NOT_FOUND" || strings.Contains(e.Message, "doesn't exist on type"):
			return fmt.Errorf("%w: %s", ErrDenied, msg)
		}
		say := say1(textos.IssuesIImpGraphQL, msg)
		return &bilingual{say, &plainErr{msg: say.es()}}
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return g.unreadable(err)
	}
	return nil
}
