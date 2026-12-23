package web

// «Mientras no mirabas»: el parte del enjambre de todos tus proyectos (/hoy/enjambre) y de uno ({proyecto}/enjambre/parte).
// Lo arma internal/parte, lo mismo que la API (docs/diseno/PARTE-DEL-ENJAMBRE.md).

import (
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/parte"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

const swarmReportAllPath = "/hoy/enjambre"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /hoy/enjambre", s.needUser(s.swarmReportAll))
		g.HandleFunc("GET /hoy/enjambre/markdown", s.needUser(s.swarmReportAllDownload))
		g.HandleFunc("POST /hoy/enjambre/visto", s.needUser(s.swarmReportAllSeen))
		p.HandleFunc("GET /{org}/{proj}/enjambre/parte", s.project(s.swarmReportOne))
		p.HandleFunc("GET /{org}/{proj}/enjambre/parte/markdown", s.project(s.swarmReportOneDownload))
		p.HandleFunc("POST /{org}/{proj}/enjambre/parte/visto", s.project(s.swarmReportOneSeen))
	})
}

// SwarmReportVM es el dato de la página del parte.
type SwarmReportVM struct {
	Page
	R            parte.Report
	All          bool   // el de todos los proyectos
	Base         string // la dirección de esta pantalla, sin consulta
	Since, Hours string // lo pedido
	Error        string // el periodo estaba mal: se enseña el de siempre
	NoMark       bool   // el informe de un agente no se marca como visto
}

func (s *Server) swarmReportSources() parte.Sources {
	return parte.Sources{Sources: s.swarmVistaSources()}
}

// swarmReportActor es quien pide el parte: el del token si la petición vino con uno.
func swarmReportActor(r *http.Request, u store.User) authz.Actor {
	if actor, token := ctxActor(r.Context()); token {
		return actor
	}
	return actorOf(&u)
}

// swarmReportPeriod lee `desde` y `horas` con la marca de lo visto. Mal pedidos, vale el periodo de siempre y vm lo dice.
func (s *Server) swarmReportPeriod(r *http.Request, user uuid.UUID, project *uuid.UUID, vm *SwarmReportVM) (parte.Period, error) {
	seen, err := parte.Seen(r.Context(), s.q, user, project)
	if err != nil {
		return parte.Period{}, err
	}
	q := r.URL.Query()
	vm.Since, vm.Hours = q.Get("desde"), q.Get("horas")
	now := time.Now()
	per, err := parte.Parse(vm.Since, vm.Hours, seen, now)
	if err != nil {
		vm.Error = "El periodo no vale: la fecha tiene que ser pasada y las horas, de 1 a 720; no los dos a la vez. Se enseña el de siempre."
		return parte.Parse("", "", seen, now)
	}
	return per, nil
}

func (s *Server) swarmReportBroken(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "parte del enjambre", "error", err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos armar el parte", "Falló la lectura. Vuelve a cargar en unos segundos.")
}

// swarmReportLoadAll arma el parte de todos los proyectos de u.
func (s *Server) swarmReportLoadAll(w http.ResponseWriter, r *http.Request, u store.User) (SwarmReportVM, bool) {
	vm := SwarmReportVM{All: true, Base: swarmReportAllPath}
	per, err := s.swarmReportPeriod(r, u.ID, nil, &vm)
	if err == nil {
		vm.R, err = s.swarmReportSources().All(r.Context(), swarmReportActor(r, u), per)
	}
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	return vm, true
}

// swarmReportLoadOne arma el de un proyecto, que es de sus miembros.
func (s *Server) swarmReportLoadOne(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (SwarmReportVM, bool) {
	vm := SwarmReportVM{Base: ref.Base() + "/enjambre/parte"}
	if u == nil {
		s.toLogin(w, r)
		return vm, false
	}
	per, err := s.swarmReportPeriod(r, u.ID, &ref.Project.ID, &vm)
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	rep, member, err := s.swarmReportSources().One(r.Context(), swarmReportActor(r, *u), ref.Project, per)
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	if !member {
		s.fail(w, r, http.StatusForbidden, "Es de los miembros", "Lo que hizo el enjambre de este proyecto lo ven sus miembros.")
		return vm, false
	}
	vm.R = rep
	return vm, true
}

func (s *Server) swarmReportAll(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, good := s.swarmReportLoadAll(w, r, u)
	if !good {
		return
	}
	vm.Page = s.pageFor(w, r, u, "Mientras no mirabas", "", Crumb{Label: "Hoy", Href: "/hoy"}, Crumb{Label: "Mientras no mirabas"})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, swarmReportPage(vm))
}

func (s *Server) swarmReportOne(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, good := s.swarmReportLoadOne(w, r, ref, u)
	if !good {
		return
	}
	page, err := s.dbPage(r.Context(), ref, u, "enjambre", "Mientras no mirabas", Crumb{Label: "Enjambre", Href: ref.Base() + "/enjambre"}, Crumb{Label: "Mientras no mirabas"})
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return
	}
	vm.Page = page
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, swarmReportPage(vm))
}

func (s *Server) swarmReportAllDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	if vm, good := s.swarmReportLoadAll(w, r, u); good {
		s.swarmReportSend(w, parte.FileName("todos", vm.R.Period), vm.R.Markdown("Mientras no mirabas", strings.TrimRight(s.cfg.BaseURL, "/"), time.Now()))
	}
}

func (s *Server) swarmReportOneDownload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, good := s.swarmReportLoadOne(w, r, ref, u); good {
		name := "Mientras no mirabas: " + ref.Org.Slug + "/" + ref.Project.Slug
		s.swarmReportSend(w, parte.FileName(ref.Project.Slug, vm.R.Period), vm.R.Markdown(name, strings.TrimRight(s.cfg.BaseURL, "/"), time.Now()))
	}
}

func (s *Server) swarmReportSend(w http.ResponseWriter, name, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(body))
}

// Download es la dirección del mismo parte en Markdown, con el periodo pedido.
func (vm SwarmReportVM) Download() string {
	q := url.Values{}
	if vm.Error == "" && vm.Since != "" {
		q.Set("desde", vm.Since)
	}
	if vm.Error == "" && vm.Hours != "" {
		q.Set("horas", vm.Hours)
	}
	if len(q) == 0 {
		return vm.Base + "/markdown"
	}
	return vm.Base + "/markdown?" + q.Encode()
}

// swarmReportMark anota hasta dónde miró u (el `hasta` del parte que tenía delante) y vuelve a la pantalla.
func (s *Server) swarmReportMark(w http.ResponseWriter, r *http.Request, u store.User, project *uuid.UUID, back string) {
	at, err := time.Parse(time.RFC3339, r.PostFormValue("hasta"))
	if err != nil {
		at = time.Now()
	}
	err = parte.MarkSeen(r.Context(), s.q, u.ID, project, at)
	s.finish(w, r, back, err, "Marcado como visto. El próximo parte empieza aquí.")
}

func (s *Server) swarmReportAllSeen(w http.ResponseWriter, r *http.Request, u store.User) {
	s.swarmReportMark(w, r, u, nil, swarmReportAllPath)
}

func (s *Server) swarmReportOneSeen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.isMember(r.Context(), ref.Project, u) {
		s.fail(w, r, http.StatusForbidden, "Es de los miembros", "Lo que hizo el enjambre de este proyecto lo ven sus miembros.")
		return
	}
	s.swarmReportMark(w, r, *u, &ref.Project.ID, ref.Base()+"/enjambre/parte")
}

// swarmReportPill es el color y el icono de la marca de cada clase.
func swarmReportPill(k vistazo.Kind) (kind, icon string) {
	switch k {
	case parte.Halted, parte.AgentStopped:
		return "accion", "circle-pause"
	case parte.QueueNeedsYou:
		return "accion", "clipboard-check"
	}
	return vistaPill(k)
}
