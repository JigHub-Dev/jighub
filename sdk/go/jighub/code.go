package jighub

import (
	"context"
	"net/url"
)

// FileRaw devuelve los bytes de un archivo tal cual (`?format=raw`, hasta 2 MiB), sin envolverlos en JSON. `ref` es `tip` (lo que
// hay si va vacío) o un número de cambio (`12` o `@12`); con un número fijo la respuesta no cambia nunca. Para el archivo con sus
// metadatos usa File. `trunk` es el tronco del que se lee (vacío: el principal). GET /api/v1/projects/{org}/{project}/file?format=raw. Permiso del token: `project.read`.
func (s *CodeService) FileRaw(ctx context.Context, org, project, path, ref, trunk string, ro ...RequestOption) ([]byte, error) {
	urlPath, err := expandPath("/api/v1/projects/{org}/{project}/file", "org", org, "project", project)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("format", "raw")
	setQuery(query, "path", path)
	setQuery(query, "ref", ref)
	setQuery(query, "trunk", trunk)
	var raw []byte
	if err := s.c.do(ctx, "GET", urlPath, query, nil, &raw, ro); err != nil {
		return nil, err
	}
	return raw, nil
}
