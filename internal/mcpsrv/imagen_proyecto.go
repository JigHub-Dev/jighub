package mcpsrv

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type setProjectImageInput struct {
	Project       string `json:"project" jsonschema:"org/proyecto"`
	ContentBase64 string `json:"content_base64" jsonschema:"base64 sin «data:»; JPG, PNG o WebP, 4 MB"`
}

type projectImageInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerProjectImage(srv *mcp.Server, s *session) {
	add(srv, "set_project_image", "Poner la imagen de un proyecto", "Sustituye la imagen (portada) de un proyecto. Cámbiala solo si te lo pidieron. Pide project.image, y quien responde por ti tiene que poder.", false, s.setProjectImage)
	add(srv, "remove_project_image", "Quitar la imagen de un proyecto", "Quita la imagen subida: vuelve a verse la del README o la portada generada. Pide lo mismo que ponerla.", false, s.removeProjectImage)
}

func (s *session) setProjectImage(ctx context.Context, in setProjectImageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, base+"/image", map[string]string{"content_base64": in.ContentBase64}, nil); err != nil {
		return "", err
	}
	return s.dice("Imagen guardada en ") + in.Project + ".", nil
}

func (s *session) removeProjectImage(ctx context.Context, in projectImageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, base+"/image", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Imagen quitada de ") + in.Project + ".", nil
}
