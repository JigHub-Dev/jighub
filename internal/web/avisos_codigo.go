package web

// «Avisarme si cambia» una función o unas líneas (internal/pathwatch, docs/diseno/AVISOS-DE-CODIGO.md). Se enseña y se añade en la
// misma página que las rutas que se siguen.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/avisos-de-codigo", s.project(s.codeWatchSave))
	})
}

func (s *Server) codeWatches() *pathwatch.CodeService {
	return pathwatch.NewCode(s.pool, s.q, s.jd)
}

type codeWatchRow struct {
	ID, Path, What, History string
	Lost, Users             bool
}

// codeWhat dice qué se sigue: la función, o las líneas donde van.
func codeWhat(c pathwatch.Code) string {
	switch {
	case c.Symbol != "":
		return c.Symbol
	case c.From == c.To:
		return "línea " + strconv.Itoa(c.From)
	}
	return "líneas " + strconv.Itoa(c.From) + "-" + strconv.Itoa(c.To)
}

func (s *Server) codeWatchSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	ctx := r.Context()
	svc := s.codeWatches()
	var err error
	if r.PostForm.Get("accion") == "dejar" {
		if id, perr := uuid.Parse(r.PostForm.Get("id")); perr == nil {
			_, err = svc.Remove(ctx, ref.Project.ID, u.ID, id)
		}
	} else {
		in := pathwatch.CodeSpec{Path: r.PostForm.Get("ruta"), Symbol: r.PostForm.Get("funcion"), Users: r.PostForm.Get("usos") != ""}
		if lines := strings.TrimSpace(r.PostForm.Get("lineas")); lines != "" {
			a, b, has := strings.Cut(lines, "-")
			if !has {
				b = a
			}
			var errA, errB error
			in.From, errA = strconv.Atoi(strings.TrimSpace(a))
			in.To, errB = strconv.Atoi(strings.TrimSpace(b))
			if errA != nil || errB != nil {
				s.fail(w, r, http.StatusUnprocessableEntity, "No se puede", pathwatch.ErrSpec.Error())
				return
			}
		}
		st, serr := s.loadStatus(ctx, ref.Project)
		if serr != nil {
			s.jigdFail(w, r, serr)
			return
		}
		_, err = svc.Add(ctx, ref.Project, u.ID, in, st.Tip)
	}
	switch {
	case errors.Is(err, pathwatch.ErrSpec), errors.Is(err, pathwatch.ErrNotThere), errors.Is(err, pathwatch.ErrAmbiguous),
		errors.Is(err, pathwatch.ErrAnalyze), errors.Is(err, pathwatch.ErrUsers), errors.Is(err, pathwatch.ErrPath):
		s.fail(w, r, http.StatusUnprocessableEntity, "No se puede", err.Error())
		return
	case errors.Is(err, pathwatch.ErrNoCode):
		s.fail(w, r, http.StatusForbidden, "No se puede", err.Error())
		return
	case errors.Is(err, pathwatch.ErrCodeLimit):
		s.fail(w, r, http.StatusTooManyRequests, "No se puede", err.Error())
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo guardar", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.avisoSet(w, "ok", "Guardado.")
	http.Redirect(w, r, ref.Base()+"/avisos-de-ruta", http.StatusSeeOther)
}
