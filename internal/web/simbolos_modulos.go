package web

// «Ir al paquete o módulo» desde una importación (internal/symbols/modulos.go): la ruta escrita se enlaza, en el código y en el
// panel «Símbolos», con la carpeta o el archivo del proyecto que trae. Lo que no está en el proyecto se queda como texto.

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/highlight"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// symModuleBudget acota lo que se pregunta a jig para enlazar las importaciones de un archivo.
const symModuleBudget = 2 * time.Second

// fileImports son las importaciones del archivo rel en @tx. Un @N no cambia: se recuerdan, salvo que jig haya fallado a medias.
func (s *Server) fileImports(ctx context.Context, p store.Project, tx uint64, rel string, data []byte) []symbols.Import {
	resolve := func() ([]symbols.Import, error) {
		lctx, stop := context.WithTimeout(ctx, symModuleBudget)
		defer stop()
		return s.symService().Imports(lctx, p, tx, rel, data)
	}
	if tx == 0 {
		out, _ := resolve()
		return out
	}
	out, err := memo(s.cache, "symmods:"+scopeKey(ctx, p)+":"+strconv.FormatUint(tx, 10)+":"+rel, forever, resolve)
	if err != nil {
		return nil
	}
	return out
}

// linkModules convierte en enlace la ruta escrita en cada importación que lleva a algo del proyecto.
func (s *Server) linkModules(ctx context.Context, p store.Project, vm *FileVM, data []byte, lines []string) []string {
	var out []string
	for _, im := range s.fileImports(ctx, p, vm.Ref.Tx, vm.Path, data) {
		if im.Path == "" || im.Line < 1 || im.Line > len(lines) {
			continue
		}
		line := lines[im.Line-1]
		if out != nil {
			line = out[im.Line-1]
		}
		linked, ok := highlight.LinkText(line, im.Name, "sim-mod", moduleHref(vm.L, im))
		if !ok {
			continue
		}
		if out == nil { // las líneas resaltadas se comparten entre peticiones: se copian antes de tocar
			out = append([]string(nil), lines...)
		}
		out[im.Line-1] = linked
	}
	if out == nil {
		return lines
	}
	return out
}

func moduleHref(l codeLinks, im symbols.Import) string {
	at := im.Path
	if at == "." {
		at = ""
	}
	if im.Dir {
		return l.Tree(at)
	}
	return l.File(at)
}

// SymImportRow es una importación del panel «Símbolos» que lleva a algo del proyecto.
type SymImportRow struct {
	Name string
	Line int
	Href string
	Dir  bool
}

// outlineImports son las de un archivo, para el panel. Si no se puede leer, el panel sale sin ellas.
func (s *Server) outlineImports(ctx context.Context, p store.Project, links codeLinks, rel string) []SymImportRow {
	info, err := s.catMemo(ctx, p, links.Tx, rel)
	if err != nil || info.Kind == "dir" || info.Size > symbols.MaxBytes {
		return nil
	}
	data, _, err := s.readMemo(ctx, p, links.Tx, rel, symbols.MaxBytes, info.Hash, info.Size)
	if err != nil {
		return nil
	}
	var out []SymImportRow
	for _, im := range s.fileImports(ctx, p, links.Tx, rel, data) {
		if im.Path != "" {
			out = append(out, SymImportRow{Name: im.Name, Line: im.Line, Href: moduleHref(links, im), Dir: im.Dir})
		}
	}
	return out
}
