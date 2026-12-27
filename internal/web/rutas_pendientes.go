package web

import (
	"context"
	"errors"

	"jighub/internal/store"
)

// El índice de rutas (path_touch) puede ir vacío o atrasado: un proyecto recién conectado o recién importado. Toda pantalla que
// lee de él dice entonces que se está calculando; nunca presenta lo que falta como si no existiera.

// errPathsPending lo devuelve una lectura que no puede contestar con verdad hasta que el índice de rutas llegue a ese @N.
var errPathsPending = errors.New("el índice de rutas todavía no llega a este @N") // idioma: no

// pathsReady dice si el índice de rutas llega a la punta del proyecto (y de paso intenta ponerlo al día).
func (s *Server) pathsReady(ctx context.Context, p store.Project) bool {
	if st, err := s.loadStatus(ctx, p); err == nil {
		return s.ensurePaths(ctx, p, st.Tip)
	}
	// Sin jigd solo se puede mirar lo guardado: al día si las rutas alcanzan al índice del tronco.
	ix, err := s.q.GetIndexState(ctx, p.ID)
	return err == nil && ix.IndexedTip > 0 && ix.TouchTip >= ix.IndexedTip
}
