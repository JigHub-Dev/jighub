package api

// `lines=12-30` en GET …/file: solo esas líneas, también de un archivo que no cabe entero en una respuesta. El archivo grande se lee
// de jig por trozos y no se guarda: quedan en memoria las líneas pedidas, hasta maxFileBytes.

import (
	"bytes"
	"net/http"
	"strconv"
	"unicode/utf8"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// spanParam lee lines; from 0 es que no vino. Con falso ya contestó.
func spanParam(w http.ResponseWriter, r *http.Request) (from, to int, good bool) {
	v := r.URL.Query().Get("lines")
	if v == "" {
		return 0, 0, true
	}
	from, to, err := histlineas.ParseSpan(v)
	if format := r.URL.Query().Get("format"); err != nil || format == "raw" || format == "sha256" {
		fail(w, http.StatusBadRequest, "invalid_request", "lines es una línea (12) o un tramo (12-30), y no va con format=raw ni sha256.")
		return 0, 0, false
	}
	return from, to, true
}

// spanWriter guarda de lo que se le escribe las líneas from..to, enteras y hasta max bytes, y cuenta todas.
type spanWriter struct {
	from, to, max int
	out           bytes.Buffer
	cur           []byte // la línea que se está recibiendo, si es de las pedidas
	count, last   int    // líneas terminadas y la última que entró
	open          bool   // hay una línea sin terminar
	full, binary  bool
}

func (s *spanWriter) Write(p []byte) (int, error) {
	n := len(p)
	s.binary = s.binary || bytes.IndexByte(p, 0) >= 0
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n') + 1
		ended := end > 0
		if !ended {
			end = len(p)
		}
		s.open = true
		if num := s.count + 1; !s.full && num >= s.from && num <= s.to {
			if s.out.Len()+len(s.cur)+end > s.max {
				s.full, s.cur = true, nil
			} else {
				s.cur = append(s.cur, p[:end]...)
			}
		}
		if ended {
			s.endLine()
		}
		p = p[end:]
	}
	return n, nil
}

func (s *spanWriter) endLine() {
	s.count++
	s.open = false
	if len(s.cur) > 0 {
		s.out.Write(s.cur)
		s.cur, s.last = s.cur[:0], s.count
	}
}

// answerSpan contesta out con las líneas que guardó s.
func answerSpan(w http.ResponseWriter, out fileJSON, s *spanWriter) {
	if s.open { // la última, sin salto de línea
		s.endLine()
	}
	if s.binary || !utf8.Valid(s.out.Bytes()) {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "No es texto en UTF-8: no tiene líneas que dar. Pídelo sin lines (o entero con format=raw).")
		return
	}
	if s.full && s.out.Len() == 0 {
		fail(w, http.StatusUnprocessableEntity, "too_large", "La línea "+strconv.Itoa(s.from)+" sola pasa de 2 MiB: baja el archivo con format=raw (en jh, «archivo ver … --a ARCHIVO»).")
		return
	}
	out.Encoding, out.Content = "utf-8", s.out.String()
	out.FromLine, out.ToLine, out.TotalLines = s.from, max(s.last, s.from-1), s.count
	ok(w, out)
}

// largeSpan es answerSpan de un archivo de más de maxFileBytes: info es lo que jig dijo de él al intentar leerlo.
func (a *API) largeSpan(w http.ResponseWriter, r *http.Request, p store.Project, fixed bool, path string, info jigd.CatInfo, from, to int) {
	if info.Size > jigd.MaxServe {
		fail(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 64 MiB y no se lee suelto: baja su carpeta con GET …/archive/punta.tar.gz?path=CARPETA.")
		return
	}
	span := &spanWriter{from: from, to: to, max: maxFileBytes}
	if _, err := a.t.JD.StreamContent(r.Context(), p.JigdProject, info.Tx, path, span); err != nil {
		a.failJD(w, err)
		return
	}
	if fixed {
		immutable(w, p)
	}
	answerSpan(w, fileJSON{Path: info.Path, Tx: info.Tx, Kind: info.Kind, Size: info.Size, Hash: info.Hash, Executable: info.Executable}, span)
}
