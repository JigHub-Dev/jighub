package web

import (
	"context"
	"log/slog"

	"jighub/internal/idioma"
	"jighub/internal/ocultos"
	"jighub/internal/openapi"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// visorAPI enseña las operaciones y los esquemas de un OpenAPI (docs/diseno/TIPOS-DE-ARCHIVO.md). El archivo es de
// cualquiera: internal/openapi lo acota y todo sale como texto; nada se llama ni se prueba desde aquí.
func (s *Server) visorAPI(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Info.Size > openapi.MaxBytes {
		return false
	}
	data, _, err := s.readMemo(ctx, p, vm.Ref.Tx, rel, openapi.MaxBytes, vm.Info.Hash, vm.Info.Size)
	if err != nil {
		slog.Warn("visor: no se pudo leer la descripción de la API", "error", err)
		return false
	}
	doc, err := memo(s.cache, "openapi:"+s.llave(ctx, p)+":"+vm.Info.Hash, forever, func() (*openapi.Doc, error) { return openapi.Parse(data) })
	if err != nil {
		return false // no es un OpenAPI: se ve como cualquier JSON o YAML
	}
	vm.Kind, vm.BState = vbase.KindAPI, vbase.BlameNone
	vm.V.Alt, vm.V.API = true, doc
	vm.V.Meta = vbase.PluralIn(ctx, doc.Ops, textos.CodigoVerOperacion, textos.CodigoVerOperaciones) + " · " + idioma.Tamano(ctx, vm.Size)
	vm.Ocultos = ocultos.Find(data)
	s.fillAuthor(ctx, vm, p)
	return true
}
