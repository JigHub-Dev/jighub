package mcpsrv

// La imagen de una organización. Lo decide /api/v1: org.profile marcado y, si es un agente, su responsable dueño.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type setOrgImageInput struct {
	Org           string `json:"org" jsonschema:"organización (nombre corto)"`
	ContentBase64 string `json:"content_base64" jsonschema:"base64 sin «data:»; JPG, PNG, WebP o GIF, 5 MB"`
}

type orgImageInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
}

func registerOrgImage(srv *mcp.Server, s *session) {
	if !s.d.NoPhotoUpload {
		add(srv, "set_org_image", "Poner la imagen de una organización", "Sustituye la imagen de una organización. Cámbiala solo si te lo pidieron. Pide org.profile.", false, s.setOrgImage)
	}
	add(srv, "remove_org_image", "Quitar la imagen de una organización", "Quita la imagen: vuelven las iniciales. Solo si te lo pidieron. Pide org.profile.", false, s.removeOrgImage)
}

func (s *session) setOrgImage(ctx context.Context, in setOrgImageInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	if in.ContentBase64 == "" {
		return "", errors.New("«content_base64» es la imagen en base64")
	}
	if err := s.call(ctx, http.MethodPut, base+"/image", map[string]any{"content_base64": in.ContentBase64}, nil); err != nil {
		return "", err
	}
	return s.dice("Imagen de ") + in.Org + s.dice(" guardada."), nil
}

func (s *session) removeOrgImage(ctx context.Context, in orgImageInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, base+"/image", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Imagen de ") + in.Org + s.dice(" quitada."), nil
}
