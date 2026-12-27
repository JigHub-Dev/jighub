package web

import (
	"bytes"
	"context"
	"log/slog"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Un archivo `.mmd` o `.mermaid` se ve dibujado, por la misma vía que el bloque ```mermaid de un README: sale su texto y la web
// lo cambia por el dibujo en un marco aislado, con su propia CSP (marco.go). Sin JavaScript se lee el texto.

// maxDiagramBytes es lo que admite Mermaid de un diagrama (su maxTextSize).
const maxDiagramBytes = 50_000

// diagramMarkdown envuelve el texto de un diagrama en un bloque que nada de dentro puede cerrar.
func diagramMarkdown(src []byte) []byte {
	longest, run := 2, 0
	for _, c := range src {
		if c != '~' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("~", longest+1)
	var b bytes.Buffer
	b.WriteString(fence + "mermaid\n")
	b.Write(src)
	b.WriteString("\n" + fence + "\n")
	return b.Bytes()
}

func (s *Server) visorDiagram(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = true
		return false
	}
	if vm.Info.Size > maxDiagramBytes {
		return vm.Fall("%s", textos.CodigoVerDiagramaGrande.T(ctx, idioma.Tamano(ctx, vm.Size)))
	}
	data, _, err := s.readMemo(ctx, p, vm.Ref.Tx, rel, vbase.MaxViewBytes, vm.Info.Hash, vm.Info.Size)
	if err != nil {
		slog.Warn("visor: no se pudo leer el diagrama", "error", err)
		return false
	}
	if textless := len(bytes.TrimSpace(data)) == 0; textless || !textHead(data) {
		return false
	}
	out, err := md.RenderReadme(diagramMarkdown(data), md.HTMLOptions{Ctx: ctx})
	if err != nil {
		return vm.Fall("%s", textos.CodigoVerDiagramaFallo.T(ctx))
	}
	vm.Kind, vm.BState = vbase.KindMarkdown, vbase.BlameNone
	vm.Rendered, vm.V.Alt = md.CopyButtons(out), true
	vm.V.Meta = textos.CodigoVerDiagrama.T(ctx)
	vm.Ocultos = ocultos.Find(data)
	s.fillAuthor(ctx, vm, p)
	return true
}
