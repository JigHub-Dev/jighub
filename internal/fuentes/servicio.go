package fuentes

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// DB son las lecturas sueltas que hacen las fuentes, con lo que pide la búsqueda de texto; lo cumple *pgxpool.Pool.
type DB = codesearch.DB

// Service junta las fuentes de un proyecto.
type Service struct {
	Q        store.Querier
	DB       DB
	JD       *jigd.Client
	Symbols  *symbols.Service // nil: no se puede preguntar por una función
	Attempts Intentos         // nil: sin lo intentado
}

// Peticion es la pregunta tal como llega. Quien la hace ya comprobó que Viewer puede leer el código del proyecto.
type Peticion struct {
	Project       store.Project
	Org, Slug     string
	Viewer        authz.Actor
	Path          string
	From, To      int
	Symbol, Trunk string
	Tx            uint64 // 0 es la punta
}

// Porque reúne las fuentes de p.
func (s *Service) Porque(ctx context.Context, p Peticion) (Respuesta, error) {
	c, err := s.resolve(ctx, p)
	if err != nil {
		return Respuesta{}, err
	}
	providers := []Proveedor{s.changes(), s.conversations(), s.documents()}
	if s.Attempts != nil {
		providers = append(providers, DeIntentos(s.Attempts))
	}
	return Reunir(ctx, c, providers...)
}
