package web

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/textos"
)

func init() {
	machinePermLabel[string(authz.ProjectImage)] = textos.ProyectoVariosPermImagenProyectos.En(idioma.ES)
}

// projectImageTools conecta la imagen por la API con el mismo tope de espacio que la web.
func (s *Server) projectImageTools() api.ProjectImageTools {
	return api.ProjectImageTools{Room: func(ctx context.Context, org, user uuid.UUID) (func(), string, error) {
		release, err := s.space.Reserve(ctx, org, gallery.MaxUploadBytes)
		var full *quota.Exceeded
		switch {
		case errors.As(err, &full):
			if why := s.space.ExplainIn(ctx, org, user, gallery.MaxUploadBytes); why != "" {
				return nil, why, nil
			}
			return nil, idioma.Mensaje(ctx, full), nil
		case errors.Is(err, espacio.ErrUnmeasured):
			return nil, idioma.Mensaje(ctx, espacio.ErrUnmeasured), nil
		}
		return release, "", err
	}}
}
