package web

// «Avisarme si cambia» una función o unas líneas (internal/pathwatch, docs/diseno/AVISOS-DE-CODIGO.md). Se enseña y se añade en la
// misma página que las rutas que se siguen.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"context"
	"jighub/internal/idioma"
	"jighub/internal/pathwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/avisos-de-codigo", s.project(s.codeWatchSave))
	})
}

func (s *Server) codeWatches() *pathwatch.CodeService {
	return pathwatch.NewCode(s.pool, s.q, s.jd)
}

// codeWhat dice qué se sigue: la función, o las líneas donde van.
func codeWhat(ctx context.Context, c pathwatch.Code) string {
	switch {
	case c.Symbol != "":
		return c.Symbol
	case c.From == c.To:
		return textos.EnjambreAgentesRutaLinea.T(ctx, c.From)
	}
	return textos.EnjambreAgentesRutaLineas.T(ctx, c.From, c.To)
}

func (s *Server) codeWatchSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAgentesRutaFormulario.T(r.Context()), textos.EnjambreAgentesRutaOtraVez.T(r.Context()))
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
				s.fail(w, r, http.StatusUnprocessableEntity, textos.EnjambreAgentesRutaNoSePuede.T(r.Context()), idioma.Mensaje(r.Context(), pathwatch.ErrSpec))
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
		s.fail(w, r, http.StatusUnprocessableEntity, textos.EnjambreAgentesRutaNoSePuede.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	case errors.Is(err, pathwatch.ErrNoCode):
		s.fail(w, r, http.StatusForbidden, textos.EnjambreAgentesRutaNoSePuede.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	case errors.Is(err, pathwatch.ErrCodeLimit):
		s.fail(w, r, http.StatusTooManyRequests, textos.EnjambreAgentesRutaNoSePuede.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.EnjambreAgentesRutaNoGuardo.T(r.Context()), textos.EnjambreAgentesRutaReintenta.T(r.Context()))
		return
	}
	s.avisoSet(w, "ok", textos.EnjambreAgentesRutaGuardado.T(r.Context()))
	http.Redirect(w, r, ref.Base()+"/avisos-de-ruta", http.StatusSeeOther)
}
