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
)

// Recados en la web (docs/diseno/RECADOS.md): desde el enjambre o el informe de un agente, una persona le dice algo a uno que
// está trabajando y ve si le llegó y si acusó. Los formularios piden una persona con sesión, como las notas: con un token se
// manda por la API, que pide el permiso marcado.

// ErrandsVM es el dato de la página «Recados a agentes».
type ErrandsVM struct {
	Page
	Base    string // /org/proyecto
	Rows    []ErrandRow
	Agent   string // a quién viene puesto el formulario
	CanSend bool
}

// ErrandRow es un recado y en qué está.
type ErrandRow struct {
	issues.Errand
	State string
}

// errandWebPerson dice si quien mira puede mandar y retirar desde la web. A quién, lo dice su relación con cada agente.
func (s *Server) errandWebPerson(ctx context.Context, ref ProjectRef, u *store.User) bool {
	if u == nil || u.Kind == "agent" {
		return false
	}
	if a, has := ctxActor(ctx); has && a.Token != nil {
		return false
	}
	return s.isMember(ctx, ref.Project, u)
}

func (s *Server) errandsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || u.Kind == "agent" || !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "enjambre", "Recados a agentes", Crumb{Label: "Enjambre", Href: ref.Base() + "/enjambre"}, Crumb{Label: "Recados"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	list, err := s.issues.ErrandsSeenBy(ctx, s.authz, actorOf(u), ref.Project, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los recados", err.Error())
		return
	}
	vm := ErrandsVM{Page: pg, Base: ref.Base(), Agent: r.URL.Query().Get("agente"), CanSend: s.errandWebPerson(ctx, ref, u)}
	now := s.issues.Now()
	for _, e := range list {
		vm.Rows = append(vm.Rows, ErrandRow{Errand: e, State: e.State(now)})
	}
	s.render(w, r, http.StatusOK, errandsView(vm))
}

// errandDone vuelve a la página con lo que pasó.
func (s *Server) errandDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, code string, err error) {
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar el recado", err.Error())
		return
	}
	s.errandReturn(w, r, ref, code)
}

// errandReturn vuelve a donde estaba el formulario. «Me toca revisar» no cuelga del proyecto y lleva su propio aviso.
func (s *Server) errandReturn(w http.ResponseWriter, r *http.Request, ref ProjectRef, code string) {
	to := r.FormValue("volver")
	if to != "/por-revisar" && !strings.HasPrefix(to, "/por-revisar?") || strings.ContainsAny(to, "\r\n") {
		s.done(w, r, ref, code, "")
		return
	}
	f := flashTexts[code]
	if code == "recado-mandado" {
		f[1] = "Recado mandado. En «Recados a agentes» del proyecto verás cuándo le llega y cuándo lo acusa."
	}
	s.avisoSet(w, f[0], f[1])
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) errandCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.errandWebPerson(ctx, ref, &u) {
		s.errandReturn(w, r, ref, "nopuedes")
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

func (s *Server) errandRetract(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		"recado-mandado":   {"ok", "Recado mandado. Aquí verás cuándo le llega y cuándo lo acusa."},
		"recado-retirado":  {"ok", "Recado retirado: si no le había llegado, ya no le llega."},
		"recado-texto":     {"aviso", "Escribe el recado, de hasta 500 caracteres."},
		"recado-horas":     {"aviso", "Un recado dura de 1 a 168 horas."},
		"recado-a-quien":   {"aviso", "Di a quién: el nombre con que trabaja el agente o el número del issue que tiene tomado, una de las dos cosas."},
		"recado-nadie":     {"aviso", "Nadie tiene tomado ese issue ahora."},
		"recado-varios":    {"aviso", "Varias personas trabajan con ese nombre: mándalo al issue que tiene tomado."},
		"recado-no-puedes": {"peligro", "Solo puede mandarle un recado quien responde por ese agente o quien gestiona el proyecto."},
		"recado-tope":      {"aviso", "Hay demasiados recados sin leer: espera a que los lea o retira alguno."},
		"recado-no":        {"aviso", "Ese recado ya no está."},
	} {
		flashTexts[k] = v
	}
}
