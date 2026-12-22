package web

// Las ventanas de congelación en la puerta (docs/diseno/VENTANAS-DE-CONGELACION.md). internal/jigd pregunta antes de cada
// escritura en un tronco, así que una ruta nueva nace cerrada; lo que entra con `jig` se frena al firmar el token
// (tokens.Freno), y por ahí las ve también la puerta de entrada (tokens.PuedeEntrar).

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/congelacion"
	"jighub/internal/jigd"
)

// wireFreeze monta el servicio y lo engancha a la puerta de entrada de tokens, a la API y al cliente de jigd.
func (s *Server) wireFreeze(pool *pgxpool.Pool, jd *jigd.Client) {
	freeze := congelacion.New(pool, s.authz)
	s.freeze = freeze
	s.exch.Frenos = append(s.exch.Frenos, freeze.Freno())
	s.api.SetFreeze(freeze)
	if jd == nil {
		return
	}
	freeze.TrunkNames = func(ctx context.Context, project string) ([]string, error) {
		res, err := jd.Trunks(ctx, project)
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, t := range res.Trunks {
			if t.State != "cerrado" {
				names = append(names, t.Name)
			}
		}
		return names, nil
	}
	freeze.ByNetwork = jd.ByNetwork()
	jd.RequireThaw(freeze.Frozen)
}
