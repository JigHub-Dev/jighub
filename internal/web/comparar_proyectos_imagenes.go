package web

// Imágenes lado a lado al comparar dos proyectos (docs/diseno/COMPARAR-PROYECTOS.md): el mismo visor y la misma respuesta que
// diff.json?imagen=1 de un cambio, pero cada lado es de su proyecto y su imagen la sirve su /crudo, con sus permisos. Quien
// llama ya decidió que se leen los dos (comparePair).

import (
	"context"
	"net/http"

	"jighub/internal/comparar"
	"jighub/internal/rls"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// comparedImagePath es la ruta que file tenía en Base: la de antes si la lista lo dio como movido, con o sin cambios.
func comparedImagePath(files []comparar.Change, file string) string {
	for _, c := range files {
		if c.Op == comparar.OpRename && c.Path == file {
			return c.OldPath
		}
	}
	return file
}

func (s *Server) compareImageJSON(ctx context.Context, w http.ResponseWriter, pair comparar.Pair, file string) {
	if !isImageName(file) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionCompararCompararRutaInvalida.T(ctx)})
		return
	}
	old := file
	if res, err := s.compareWalk(ctx, pair); err == nil {
		old = comparedImagePath(res.Files, file)
	}
	side := func(of comparar.Side, rel string) (*imageSide, error) {
		sctx, ref := inTrunk(rls.WithOrg(ctx, of.Org.ID), vbase.ProjectRef{Org: of.Org, Project: of.Project}, of.Trunk)
		return s.imageSideOf(sctx, ref, of.Tx, rel)
	}
	var out imagePair
	var err error
	out.Before, err = side(pair.Base, old)
	if err == nil {
		out.After, err = side(pair.Head, file)
	}
	switch {
	case err != nil:
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoImagen.T(ctx), err)})
	case out.Before == nil && out.After == nil:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararNoEnLados.T(ctx)})
	default:
		out.setDelta(ctx)
		s.writeBuiltJSON(ctx, w, out) // sin guardar en el navegador: los permisos de los dos lados se miran en cada petición
	}
}
