package mcpsrv

// La foto de la cuenta del token. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noPhotoInput struct{}

type setPhotoInput struct {
	ContentBase64 string `json:"content_base64" jsonschema:"JPG, PNG, WebP o GIF de hasta 5 MB, en base64"`
}

func registerProfilePhoto(srv *mcp.Server, s *session) {
	if !s.d.NoPhotoUpload {
		add(srv, "set_profile_photo", "Poner tu foto", "Sustituye la foto de la cuenta de esta conexión (la tuya, si eres un agente). Necesita el permiso user.profile.", false, s.setProfilePhoto)
	}
	add(srv, "remove_profile_photo", "Quitar tu foto", "Quita la foto de la cuenta de esta conexión: vuelven a salir las iniciales. Necesita el permiso user.profile.", false, s.removeProfilePhoto)
}

func (s *session) setProfilePhoto(ctx context.Context, in setPhotoInput) (string, error) {
	if in.ContentBase64 == "" {
		return "", errors.New("«content_base64» es la imagen en base64")
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/user/avatar", in, nil); err != nil {
		return "", err
	}
	return s.dice("Foto guardada."), nil
}

func (s *session) removeProfilePhoto(ctx context.Context, _ noPhotoInput) (string, error) {
	if err := s.call(ctx, http.MethodDelete, "/api/v1/user/avatar", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Foto quitada."), nil
}
