package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Recados en la web (docs/diseno/RECADOS.md): desde el enjambre o el informe de un agente, una persona le dice algo a uno que
// está trabajando y ve si le llegó y si acusó. Los formularios piden una persona con sesión, como las notas: con un token se
// manda por la API, que pide el permiso marcado.

// errandWebPerson dice si quien mira puede mandar y retirar desde la web. A quién, lo dice su relación con cada agente.
func (s *Server) errandWebPerson(ctx context.Context, ref vbase.ProjectRef, u *store.User) bool {
	if u == nil || u.Kind == "agent" {
		return false
	}
	if a, has := ctxActor(ctx); has && a.Token != nil {
		return false
	}
	return s.isMember(ctx, ref.Project, u)
}

func (s *Server) errandsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || u.Kind == "agent" || !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "enjambre", textos.EnjambreParteRecadosTitulo.T(ctx), vbase.Crumb{Label: textos.BarraEnjambre.T(ctx), Href: ref.Base() + "/enjambre"}, vbase.Crumb{Label: textos.EnjambreParteRecadosMiga.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	list, err := s.issues.ErrandsSeenBy(ctx, s.authz, actorOf(u), ref.Project, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoLeimosRecados.T(ctx), err.Error())
		return
	}
	vm := vbase.ErrandsVM{Page: pg, Base: ref.Base(), Agent: r.URL.Query().Get("agente"), CanSend: s.errandWebPerson(ctx, ref, u)}
	now := s.issues.Now()
	for _, e := range list {
		vm.Rows = append(vm.Rows, vbase.ErrandRow{Errand: e, State: e.State(now)})
	}
	s.render(w, r, http.StatusOK, vbase.ErrandsView(vm))
}

// errandDone vuelve a la página con lo que pasó.
func (s *Server) errandDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, code string, err error) {
	switch {
	case errors.Is(err, issues.ErrErrandText):
		code = "recado-texto"
	case errors.Is(err, issues.ErrErrandHours):
		code = "recado-horas"
	case errors.Is(err, issues.ErrErrandTarget):
		code = "recado-a-quien"
	case errors.Is(err, issues.ErrErrandNobody):
		code = "recado-nadie"
	case errors.Is(err, issues.ErrErrandAmbiguous):
		code = "recado-varios"
	case errors.Is(err, issues.ErrErrandForbidden), errors.Is(err, issues.ErrErrandPerson):
		code = "recado-no-puedes"
	case errors.Is(err, issues.ErrErrandLimit):
		code = "recado-tope"
	case errors.Is(err, issues.ErrNoErrand):
		code = "recado-no"
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoGuardamosRecado.T(r.Context()), err.Error())
		return
	}
	s.done(w, r, ref, code, "")
}

func (s *Server) errandCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.errandWebPerson(ctx, ref, &u) {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	number := func(k string) int {
		v := strings.TrimPrefix(formVal(r, k), "#")
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return -1
		}
		return n
	}
	to, err := s.issues.ErrandTarget(ctx, convProject(ref), u.ID, formVal(r, "agente"), number("issue"))
	var relation string
	if err == nil {
		relation, err = s.issues.ErrandRelationFor(ctx, s.authz, actorOf(&u), ref.Project, to.Account)
	}
	if err == nil {
		_, err = s.issues.AddErrand(ctx, convProject(ref), to, issues.ErrandSender{User: u.ID, Name: u.Handle, Relation: relation},
			r.PostFormValue("texto"), number("horas"))
	}
	s.errandDone(w, r, ref, "recado-mandado", err)
}

func (s *Server) errandRetract(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.errandWebPerson(ctx, ref, &u) {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	s.errandDone(w, r, ref, "recado-retirado", s.issues.DeleteErrand(ctx, s.authz, actorOf(&u), ref.Project, convProject(ref), id))
}

func (s *Server) routesErrands(p *http.ServeMux) {
	const b = "/{org}/{proj}/enjambre/recados"
	p.HandleFunc("GET "+b, s.project(s.errandsPage))
	// ProjectRead: quién puede escribirle a cada agente lo decide su relación con él (issues.ErrandRelationFor).
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectRead, s.errandCreate)))
	p.HandleFunc("POST "+b+"/{id}/retirar", s.project(s.writer(authz.ProjectRead, s.errandRetract)))
}

func init() {
	for k, v := range map[string][2]string{
		"recado-mandado":   {"ok", "Recado mandado. Aquí verás cuándo le llega y cuándo lo acusa."},                                                    // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-retirado":  {"ok", "Recado retirado: si no le había llegado, ya no le llega."},                                                         // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-texto":     {"aviso", "Escribe el recado, de hasta 500 caracteres."},                                                                   // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-horas":     {"aviso", "Un recado dura de 1 a 168 horas."},                                                                              // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-a-quien":   {"aviso", "Di a quién: el nombre con que trabaja el agente o el número del issue que tiene tomado, una de las dos cosas."}, // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-nadie":     {"aviso", "Nadie tiene tomado ese issue ahora."},                                                                           // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-varios":    {"aviso", "Varias personas trabajan con ese nombre: mándalo al issue que tiene tomado."},                                   // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-no-puedes": {"peligro", "Solo puede mandarle un recado quien responde por ese agente o quien gestiona el proyecto."},                   // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-tope":      {"aviso", "Hay demasiados recados sin leer: espera a que los lea o retira alguno."},                                        // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recado-no":        {"aviso", "Ese recado ya no está."},                                                                                        // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
	} {
		flashTexts[k] = v
	}
}
