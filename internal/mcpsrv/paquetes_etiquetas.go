package mcpsrv

// set_package_tag: pone, mueve o quita una etiqueta (latest, beta) de un paquete (PUT y DELETE …/tags/{etiqueta}), como
// `jh paquete etiquetar`.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type packageTagInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Format  string `json:"format" jsonschema:"npm, cargo, pypi, oci o generic"`
	Name    string `json:"name" jsonschema:"nombre del paquete, sin la organización"`
	Tag     string `json:"tag" jsonschema:"la etiqueta, por ejemplo latest o beta"`
	Version string `json:"version,omitempty" jsonschema:"la versión a la que apunta; no hace falta con remove"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita la etiqueta"`
}

func registerPackageTags(srv *mcp.Server, s *session) {
	add(srv, "set_package_tag", "Etiqueta de un paquete", "Pone, mueve o quita una etiqueta de versión de un paquete; quien instala por ella recibe esa versión. Pide package.publish.", false, s.setPackageTag)
}

func (s *session) setPackageTag(ctx context.Context, in packageTagInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name := in.Name
	if _, short, ok := strings.Cut(name, "/"); ok {
		name = short
	}
	bad := func(x string) bool { return x == "" || x == "." || x == ".." || strings.ContainsAny(x, "/?#%") }
	if bad(name) || bad(in.Format) || bad(in.Tag) {
		return "", errors.New("di el formato (npm, cargo, pypi, oci o generic), el nombre del paquete y la etiqueta")
	}
	path := base + "/packages/" + url.PathEscape(in.Format) + "/" + url.PathEscape(name) + "/tags/" + url.PathEscape(in.Tag)
	if in.Remove {
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return s.dice("Etiqueta quitada."), nil
	}
	if in.Version == "" {
		return "", errors.New("di «version», o remove=true para quitar la etiqueta")
	}
	if err := s.call(ctx, http.MethodPut, path, map[string]any{"version": in.Version}, nil); err != nil {
		return "", err
	}
	return s.dice("Etiqueta puesta."), nil
}
