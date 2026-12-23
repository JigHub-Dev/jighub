package web

// Qué cambian una propuesta o un @N en las dependencias (internal/deps/review.go, docs/diseno/DEPENDENCIAS.md). Se calcula al
// pedirlo: la página de la propuesta trae solo el enlace. Los paquetes los ve quien lee el código; los fallos, quien puede
// entrar cambios, como los avisos.

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/deps/lockfile"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// DepsRevVM es el dato de la página y del panel.
type DepsRevVM struct {
	Page
	Panel          bool
	What, BackHref string
	URL            string // la página entera
	Version        int    // de la propuesta
	Faults         bool
	Err            string
	Review         deps.Review
}

// depsTouched dice si un cambio toca algún archivo de bloqueo.
func depsTouched(paths ...string) bool { return slices.ContainsFunc(paths, lockfile.Recognizes) }

func depsChangeTouches(files []jigd.Change) bool {
	return slices.ContainsFunc(files, func(f jigd.Change) bool { return lockfile.Recognizes(f.Path) })
}

func depsProposalTouches(changes []proposals.Change) bool {
	return slices.ContainsFunc(changes, func(c proposals.Change) bool { return depsTouched(c.Path, c.OldPath) })
}

func depsReviewURL(base, key string, n uint64) string {
	return base + "/dependencias/revision?" + key + "=" + strconv.FormatUint(n, 10)
}

// depsBumpLabel es lo que le pasa a un paquete, con su etiqueta.
func depsBumpLabel(b deps.Bump) (kind, label, versions string) {
	switch {
	case len(b.From) == 0:
		return "info", "nuevo", strings.Join(b.To, ", ")
	case len(b.To) == 0:
		return "neutro", "quitado", strings.Join(b.From, ", ")
	}
	return "neutro", "cambia", strings.Join(b.From, ", ") + " → " + strings.Join(b.To, ", ")
}

func (s *Server) depsReviewPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	r, release, ok := s.depsRoom(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := r.Context()
	q := r.URL.Query()
	n, err := strconv.ParseUint(strings.TrimPrefix(q.Get("propuesta")+q.Get("cambio"), "@"), 10, 31)
	if err != nil || n == 0 || (q.Get("propuesta") == "") == (q.Get("cambio") == "") {
		s.notFound(w, r)
		return
	}
	vm := DepsRevVM{Panel: q.Get("parte") == "panel" && r.Header.Get("HX-Request") == "true", Faults: s.can(ctx, u, authz.ProjectLand, ref)}
	var sides []deps.ReviewSide
	var omitted int
	if q.Get("propuesta") != "" {
		if s.props == nil {
			s.notFound(w, r)
			return
		}
		vm.What, vm.BackHref = "la propuesta #"+strconv.FormatUint(n, 10), ref.Base()+"/propuestas/"+strconv.FormatUint(n, 10)
		vm.URL = depsReviewURL(ref.Base(), "propuesta", n)
		pr, err := s.props.Get(ctx, ref.Project, int(n))
		if errors.Is(err, proposals.ErrNotFound) {
			s.notFound(w, r)
			return
		} else if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Version = pr.Rev
		_, list, left, err := s.props.Sides(ctx, ref.Project, pr, lockfile.Recognizes, deps.MaxReviewFiles, deps.MaxReviewBytes, deps.MaxReviewTotal)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		omitted = left
		for _, x := range list {
			sides = append(sides, deps.ReviewSide{Path: x.Path, Before: x.Before, After: x.After})
		}
	} else {
		vm.What, vm.BackHref = txs(n), txHref(ref.Base(), n)
		vm.URL = depsReviewURL(ref.Base(), "cambio", n)
		var since uint64
		if raw := strings.TrimPrefix(q.Get("desde"), "@"); raw != "" {
			if since, err = strconv.ParseUint(raw, 10, 63); err != nil || since == 0 || since >= n {
				s.notFound(w, r)
				return
			}
			vm.What = "el tramo " + txs(since) + ".." + txs(n)
			vm.URL += "&desde=" + strconv.FormatUint(since, 10)
		}
		if s.jd == nil {
			s.notFound(w, r)
			return
		}
		sides, omitted, err = s.deps.ChangeSides(ctx, s.jd, ref.Project, since, n)
		if errors.Is(err, deps.ErrNoChange) {
			vm.Err = "Ese @N no está en el índice del proyecto."
		} else if err != nil {
			s.jigdFail(w, r, err)
			return
		}
	}
	if vm.Review, err = s.deps.Review(ctx, sides, vm.Faults); err != nil {
		slog.ErrorContext(ctx, "revisión de dependencias", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comparar las dependencias", "Vuelve a intentarlo en un momento.")
		return
	}
	vm.Review.Omitted += omitted
	// El panel pide solo el trozo: sin armar la página, que se llevaría el aviso pendiente.
	if vm.Panel {
		s.render(w, r, http.StatusOK, depsReviewBody(vm))
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "dependencias", "Dependencias de "+vm.What, Crumb{Label: "Dependencias", Href: ref.Base() + "/dependencias"}, Crumb{Label: vm.What, Href: vm.BackHref})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, depsReviewView(vm))
}
