package web

// Lo que de un archivo de configuración que jighub lee no va a funcionar, al verlo y para quien puede arreglarlo. CODEOWNERS y
// las plantillas de issue tienen su propio aviso; esto cubre lo demás (internal/revisarconfig).

import (
	"context"
	"log/slog"
	"path"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/lenguajes"
	"jighub/internal/revisarconfig"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// reviewableConfig dice si rel es un archivo que revisarconfig sabe mirar solo, sin el resto del árbol.
func reviewableConfig(rel string) bool {
	if rel == lenguajes.ArchivoAtributos || rel == ".editorconfig" || strings.HasSuffix(rel, "/.editorconfig") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(rel), ".jighub/") && !strings.HasPrefix(rel, ".jighub/ISSUE_TEMPLATE/")
}

// editorConfigMax son las carpetas por debajo de la raíz en que se busca un `.editorconfig`: las mismas que mira
// web/src/islands/editorconfig.js.
const editorConfigMax = 6

// editorConfigs da, de las carpetas de rel a @l.Tx, las que tienen un `.editorconfig` y su dirección. La que no se pudo mirar
// va también: es mejor que la página la pida a perder la sangría del proyecto.
func (s *Server) editorConfigs(ctx context.Context, p store.Project, l vbase.CodeLinks, rel string) map[string]string {
	out := map[string]string{}
	parts := strings.Split(rel, "/")
	dir := ""
	for n := range min(len(parts)-1, editorConfigMax) + 1 {
		if n > 0 {
			dir = path.Join(dir, parts[n-1])
		}
		file := path.Join(dir, ".editorconfig")
		has, err := memo(s.cache, "editorconfig:"+s.ambito(ctx, p)+":"+strconv.FormatUint(l.Tx, 10)+":"+dir, forever, func() (bool, error) {
			info, err := s.jd.Cat(ctx, p.JigdProject, l.Tx, file)
			if jigd.IsNotFound(err) {
				return false, nil
			}
			return err == nil && info.Kind != "dir", err
		})
		if has || err != nil {
			out[dir] = l.Raw(file)
		}
	}
	return out
}

// foldersWithoutEditorConfig son las carpetas de rel que seguro no tienen `.editorconfig`: el editor no las pide.
func (s *Server) foldersWithoutEditorConfig(ctx context.Context, p store.Project, l vbase.CodeLinks, rel string) []string {
	has := s.editorConfigs(ctx, p, l, rel)
	var out []string
	parts := strings.Split(rel, "/")
	for n := range min(len(parts)-1, editorConfigMax) + 1 {
		dir := path.Join(parts[:n]...)
		if _, ok := has[dir]; !ok {
			out = append(out, dir)
		}
	}
	return out
}

// configProblems son los avisos de rel en @tx. tip es la punta, o 0 si no se sabe.
func (s *Server) configProblems(ctx context.Context, p store.Project, tx, tip uint64, rel string) []string {
	report := revisarconfig.Check(revisarconfig.Input{Paths: []string{rel}, Tip: tip, Read: func(path string, max int) ([]byte, bool) {
		b, info, err := s.jd.ReadHead(ctx, p.JigdProject, tx, path, int64(max))
		if err != nil {
			slog.WarnContext(ctx, "configuración: no se pudo leer", "ruta", path, "error", err)
			return nil, false
		}
		return b, int64(len(b)) >= info.Size
	}})
	var out []string
	for _, x := range report.Problems {
		if x.Line > 0 {
			out = append(out, textos.CodigoVerLineaProblema.T(ctx, x.Line, x.MessageIn(ctx)))
		} else {
			out = append(out, x.MessageIn(ctx))
		}
	}
	return out
}
