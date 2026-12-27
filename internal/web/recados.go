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

// errandDone vuelve a la página con lo que pasó. to es a quién iba, cuando ya se sabe.
func (s *Server) errandDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, code string, to issues.ErrandTarget, err error) {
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
	if back := errandFromInicio(r); back != "" {
		s.errandBack(w, r, ref, back, code, to)
		return
	}
	s.done(w, r, ref, code, "")
}

// errandFromInicio es a qué vista de Inicio volver; vacío si el recado no salió de allí.
func errandFromInicio(r *http.Request) string {
	switch v := r.PostFormValue("volver"); v {
	case "/", "/?todas=1":
		return v
	}
	return ""
}

// errandBack vuelve a Inicio, que no pide nada a jig: la portada del proyecto sí, y con jig caído decía que no se había
// podido cuando el recado ya estaba guardado. Lo que no salió deja escrito lo que se tecleó (finish).
func (s *Server) errandBack(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, back, code string, to issues.ErrandTarget) {
	ctx := r.Context()
	if code != "recado-mandado" {
		_, text, _ := flashIn(ctx, code)
		s.finish(w, r, back, errString(text), "")
		return
	}
	lines, err := s.issues.LiveProgress(ctx, ref.Project.ID)
	stuck := err != nil // sin saberlo, no se dice que ya no lo está
	for _, l := range lines {
		stuck = stuck || l.Stuck && l.Account == to.Account && strings.EqualFold(l.Agent, to.Agent)
	}
	if !stuck {
		s.avisoSet(w, "aviso", textos.InicioRecadoYaNo.T(ctx, to.Agent))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.finish(w, r, back, nil, textos.InicioRecadoGuardado.T(ctx, to.Agent))
}

func (s *Server) errandCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.errandWebPerson(ctx, ref, &u) {
		s.errandDone(w, r, ref, "nopuedes", issues.ErrandTarget{}, nil)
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
	s.errandDone(w, r, ref, "recado-mandado", to, err)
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
	s.errandDone(w, r, ref, "recado-retirado", issues.ErrandTarget{}, s.issues.DeleteErrand(ctx, s.authz, actorOf(&u), ref.Project, convProject(ref), id))
}

func (s *Server) routesErrands(p *http.ServeMux) {
	const b = "/{org}/{proj}/enjambre/recados"
	p.HandleFunc("GET "+b, s.project(s.errandsPage))
	// ProjectRead: quién puede escribirle a cada agente lo decide su relación con él (issues.ErrandRelationFor).
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectRead, s.errandCreate)))
	p.HandleFunc("POST "+b+"/{id}/retirar", s.project(s.writer(authz.ProjectRead, s.errandRetract)))
}

func init() {
	flashAdd("recado-mandado", "ok", textos.EnjambreParteFlashRecadoMandado)
	flashAdd("recado-retirado", "ok", textos.EnjambreParteFlashRecadoRetirado)
	flashAdd("recado-texto", "aviso", textos.EnjambreParteFlashRecadoTexto)
	flashAdd("recado-horas", "aviso", textos.EnjambreParteFlashRecadoHoras)
	flashAdd("recado-a-quien", "aviso", textos.EnjambreParteFlashRecadoAQuien)
	flashAdd("recado-nadie", "aviso", textos.EnjambreParteFlashRecadoNadie)
	flashAdd("recado-varios", "aviso", textos.EnjambreParteFlashRecadoVarios)
	flashAdd("recado-no-puedes", "peligro", textos.EnjambreParteFlashRecadoNoPuedes)
	flashAdd("recado-tope", "aviso", textos.EnjambreParteFlashRecadoTope)
	flashAdd("recado-no", "aviso", textos.EnjambreParteFlashRecadoNo)
}
