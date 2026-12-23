package web

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/quota"
)

func init() { machinePermLabel[string(authz.ProjectImage)] = "imagen de proyectos" }

// projectImageTools conecta la imagen por la API con el mismo tope de espacio que la web.
func (s *Server) projectImageTools() api.ProjectImageTools {
	return api.ProjectImageTools{Room: func(ctx context.Context, org, user uuid.UUID) (func(), string, error) {
		release, err := s.space.Reserve(ctx, org, gallery.MaxUploadBytes)
		var full *quota.Exceeded
		switch {
		case errors.As(err, &full):
			if why := s.space.Explain(ctx, org, user, gallery.MaxUploadBytes); why != "" {
				return nil, why, nil
			}
			return nil, full.Error(), nil
		case errors.Is(err, espacio.ErrUnmeasured):
			return nil, espacio.ErrUnmeasured.Error(), nil
		}
		return release, "", err
	}}
}
