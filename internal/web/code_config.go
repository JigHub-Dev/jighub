package web

// Lo que de un archivo de configuración que jighub lee no va a funcionar, al verlo y para quien puede arreglarlo. CODEOWNERS y
// las plantillas de issue tienen su propio aviso; esto cubre lo demás (internal/revisarconfig).

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"jighub/internal/lenguajes"
	"jighub/internal/revisarconfig"
	"jighub/internal/store"
)

// reviewableConfig dice si rel es un archivo que revisarconfig sabe mirar solo, sin el resto del árbol.
func reviewableConfig(rel string) bool {
	if rel == lenguajes.ArchivoAtributos || rel == ".editorconfig" || strings.HasSuffix(rel, "/.editorconfig") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(rel), ".jighub/") && !strings.HasPrefix(rel, ".jighub/ISSUE_TEMPLATE/")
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
			out = append(out, "línea "+strconv.Itoa(x.Line)+": "+x.Message)
		} else {
			out = append(out, x.Message)
		}
	}
	return out
}
