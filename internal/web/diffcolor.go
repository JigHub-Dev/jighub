package web

// El color del diff va aparte (diff.json?archivo=…&color=1): la isla pinta primero el texto y pide el color de cada archivo
// que se mira, así colorear no retrasa el diff ni pesa en los archivos que nadie abre. Sin color se contesta igual de bien.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"jighub/internal/highlight"
	"jighub/internal/jigd"
)

var errSinColor = errors.New("sin color") // idioma: no (interno)

func wantsColour(r *http.Request) bool { return r.URL.Query().Get("color") != "" }

// colourOff contesta, sin leer ningún diff, la petición de color de una instalación que no lo tiene encendido
// (JIGHUB_DIFF_COLOR): la de una pestaña abierta antes de apagarlo o la de quien escriba la dirección.
func (s *Server) colourOff(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.DiffColor || !wantsColour(r) {
		return false
	}
	s.writeJSON(w, http.StatusOK, map[string][]string{"hl": nil})
	return true
}

// diffColour es el color de un diff (highlight.Diff), guardado por su contenido. nil si no hay; eso no se guarda, porque
// puede ser falta de hueco y la próxima vez salir.
func (s *Server) diffColour(ctx context.Context, path, oldPath, diff string) []string {
	if diff == "" || len(diff) > highlight.MaxDiffBytes {
		return nil
	}
	h := sha256.Sum256([]byte(path + "\x00" + oldPath + "\x00" + diff))
	out, _ := memo(s.cache, "color:"+hex.EncodeToString(h[:]), forever, func() ([]string, error) {
		if hl := highlight.Diff(ctx, path, oldPath, diff); hl != nil {
			return hl, nil
		}
		return nil, errSinColor
	})
	return out
}

// writeColour contesta el color de un archivo. cache es lo que el navegador puede guardar una respuesta con color.
func (s *Server) writeColour(w http.ResponseWriter, ctx context.Context, cache, path, oldPath, diff string) {
	hl := s.diffColour(ctx, path, oldPath, diff)
	if hl == nil {
		cache = "no-store"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	_ = json.NewEncoder(w).Encode(map[string][]string{"hl": hl})
}

// fileOf es el archivo path de un diff, o uno vacío.
func fileOf(d jigd.Diff, path string) jigd.FileDiff {
	for _, f := range d.Files {
		if f.Path == path {
			return f
		}
	}
	return jigd.FileDiff{}
}
