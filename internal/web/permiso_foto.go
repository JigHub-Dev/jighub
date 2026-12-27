package web

import (
	"context"
	"errors"

	"jighub/internal/api"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

// avatarTools da a la API de la foto de perfil lo que la web ya aplica: si se puede subir, el espacio y el índice de fotos.
func (s *Server) avatarTools() api.AvatarTools {
	return api.AvatarTools{Upload: s.cfg.PhotoUpload, Changed: s.photos.drop, Room: func(ctx context.Context, who store.User, size int64) (string, error) {
		err := s.photoRoom(idioma.Con(ctx, string(idioma.ES)), who, size) // la API no se traduce
		var refused errString
		if errors.As(err, &refused) {
			return refused.Error(), nil
		}
		return "", err
	}}
}
