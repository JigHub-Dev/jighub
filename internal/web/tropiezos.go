package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Tropiezos: los errores que jig devolvió a los agentes, agrupados por jig (`cuts`). Enseñan rutas y mensajes, así que son de los
// miembros; marcar uno como resuelto es de quien mantiene el proyecto.

// TropiezoEjemplo es una de las veces que se dio en este proyecto.
type TropiezoEjemplo struct {
	Agent, Message string
	At             time.Time
}

// Tropiezo es un grupo de errores, visto desde un proyecto.
type Tropiezo struct {
	ID, Op, Code, Message string
	Here, Total           int // veces en este proyecto y en todos
	Last                  time.Time
	Reopened              bool
	Resolved              *jigd.CutResolved
	Agents                []string // los que aparecen en los ejemplos de este proyecto
	Examples              []TropiezoEjemplo
	CanResolve            bool
	AdminOnly             bool // podría marcarlo, pero se da también fuera del proyecto y jig solo se lo deja a quien lo administra
}

// TropiezosVM es la pantalla Tropiezos.
type TropiezosVM struct {
	Page
	Outsider  bool
	Abiertos  []Tropiezo
	Resueltos []Tropiezo
	Total     int // cuántos grupos tiene jig para el proyecto (la lista trae 50)
	Tip       uint64
	Flash     string
	Hidden    bool // jig no entrega los tropiezos con el permiso de la persona: la página abre y lo dice
}

const tropiezoFueraDelProyecto = "Se da también fuera de este proyecto: lo marca como resuelto quien administra el servidor de jig."

var tropiezoFlash = map[string]string{
	"resuelto": "Tropiezo marcado como resuelto. Si vuelve a pasar con un jig más nuevo, se reabre solo.",
	"tx":       "Escribe el número del cambio que lo arregló, entre 1 y la punta del tronco.",
	"nodisp":   "No se pudo marcar: ese dato no está disponible ahora en esta instalación.",
}

// cutBeyond dice si jig no deja marcar el tropiezo desde este proyecto: por red jighub pide `project:<nombre>:land` para
// `cuts_resolve`, y con ese alcance jig solo marca el que se da entero en él. Por el socket no hay alcances.
func cutBeyond(c jigd.Cut, project string, byNetwork bool) bool {
	return byNetwork && !(len(c.Projects) == 1 && c.Projects[project] == c.Count)
}

// cutsRefused dice si jig se negó a entregar o cambiar los tropiezos con el permiso de la persona (desde `@194` los pide con
// alcance global, que no se le da a nadie).
func cutsRefused(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && (je.Code == "Forbidden" || je.Code == "Unauthorized" || je.Code == jigd.CodeOutdated)
}

// canResolveCut dice si la persona mantiene todos los proyectos en los que se da el tropiezo: resolverlo vale para todos.
func (s *Server) canResolveCut(ctx context.Context, ref ProjectRef, u *store.User, c jigd.Cut) bool {
	if u == nil || !s.can(ctx, u, authz.ProjectSettings, ref) {
		return false
	}
	all, err := s.q.ListAllProjects(ctx)
	if err != nil {
		return false
	}
	mine := map[string]bool{}
	for _, p := range all {
		if _, hit := c.Projects[p.JigdProject]; hit && p.JigdDoubtMs == nil && s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(p)) {
			mine[p.JigdProject] = true
		}
	}
	return len(mine) == len(c.Projects)
}

func (s *Server) tropiezoView(ctx context.Context, ref ProjectRef, u *store.User, c jigd.Cut) Tropiezo {
	name := ref.Project.JigdProject
	t := Tropiezo{ID: c.ID, Op: c.Op, Code: c.Code, Message: c.Message, Here: c.Projects[name], Total: c.Count, Last: time.UnixMilli(c.LastMs), Reopened: c.State == "reabierto"}
	if c.State == "resuelto" {
		t.Resolved = c.Resolved
	} else {
		may, beyond := s.canResolveCut(ctx, ref, u, c), cutBeyond(c, name, s.jd.ByNetwork())
		t.CanResolve, t.AdminOnly = may && !beyond, may && beyond
	}
	seen := map[string]bool{}
	add := func(agent string) {
		if agent != "" && agent != "?" && !seen[agent] {
			seen[agent] = true
			t.Agents = append(t.Agents, agent)
		}
	}
	if t.Here == t.Total { // la cuenta por agente de jig suma todos los proyectos: solo vale si no se dio en otro
		for _, a := range c.Agents {
			add(a.Agent)
		}
	}
	for _, e := range c.Examples {
		if e.Project == nil || *e.Project != name { // los ejemplos de otros proyectos no se enseñan aquí
			continue
		}
		ex := TropiezoEjemplo{Message: e.Message, At: time.UnixMilli(e.Ms)}
		if e.Agent != nil {
			ex.Agent = *e.Agent
			add(ex.Agent)
		}
		t.Examples = append(t.Examples, ex)
	}
	return t
}

func (s *Server) cutsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "enjambre", "Tropiezos", Crumb{Label: "Enjambre", Href: ref.Base() + "/enjambre"}, Crumb{Label: "Tropiezos"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := TropiezosVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), Tip: pg.Status.Tip, Flash: tropiezoFlash[r.URL.Query().Get("r")]}
	if !vm.Outsider {
		cuts, total, err := s.jd.Cuts(ctx, ref.Project.JigdProject, "all", "")
		switch {
		case cutsRefused(err):
			slog.Warn("tropiezos: jig no los entrega", "proyecto", ref.Project.Slug, "error", err)
			vm.Hidden = true
		case err != nil:
			s.jigdFail(w, r, err)
			return
		}
		vm.Total = total
		for _, c := range cuts {
			t := s.tropiezoView(ctx, ref, u, c)
			if t.Resolved != nil {
				vm.Resueltos = append(vm.Resueltos, t)
			} else {
				vm.Abiertos = append(vm.Abiertos, t)
			}
		}
	}
	s.render(w, r, http.StatusOK, cutsPageView(vm))
}

func (s *Server) resolveCut(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	back := ref.Base() + "/enjambre/tropiezos"
	deny := func() {
		s.fail(w, r, http.StatusForbidden, "No puedes marcar este tropiezo", "Lo marca como resuelto quien mantiene todos los proyectos en los que se da.")
	}
	if u == nil || !s.isMember(ctx, p, u) || !s.can(ctx, u, authz.ProjectSettings, ref) {
		deny()
		return
	}
	// El tropiezo tiene que ser de este proyecto: el registro de jig es común a todos.
	id := r.PathValue("id")
	cuts, _, err := s.jd.Cuts(ctx, p.JigdProject, "all", id)
	if cutsRefused(err) {
		http.Redirect(w, r, back+"?r=nodisp", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if len(cuts) != 1 || cuts[0].Projects[p.JigdProject] == 0 {
		s.fail(w, r, http.StatusNotFound, "No existe ese tropiezo", "Puede que jig ya lo haya descartado por antiguo.")
		return
	}
	if !s.canResolveCut(ctx, ref, u, cuts[0]) {
		deny()
		return
	}
	if cutBeyond(cuts[0], p.JigdProject, s.jd.ByNetwork()) {
		s.fail(w, r, http.StatusForbidden, "Este tropiezo no se marca desde aquí", tropiezoFueraDelProyecto)
		return
	}
	tx, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("tx")), "@"), 10, 64)
	if err != nil || tx == 0 {
		http.Redirect(w, r, back+"?r=tx", http.StatusSeeOther)
		return
	}
	note := strings.TrimSpace(r.PostFormValue("nota"))
	if len(note) > 500 {
		note = strings.ToValidUTF8(note[:500], "")
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	ctx, cancel := jigd.Uncut(ctx) // jig puede dar el corte por resuelto aunque se corte la petición, y tiene que constar
	defer cancel()
	err = s.jd.ResolveCut(ctx, p.JigdProject, cuts[0].ID, tx, note, u.Handle, false)
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "tropiezo.resolve", ResourceKind: "tropiezo", ResourceID: p.Slug + "/" + cuts[0].ID, Result: result, IP: clientIP(r),
		Detail: map[string]any{"proyecto": p.Slug, "cambio": tx, "operacion": cuts[0].Op}}.By(authz.ActorOf(*u)))
	if err != nil {
		if cutsRefused(err) {
			http.Redirect(w, r, back+"?r=nodisp", http.StatusSeeOther)
			return
		}
		var je *jigd.Error
		if errors.As(err, &je) && (je.Code == "NotFound" || je.Code == "InvalidArgument") {
			http.Redirect(w, r, back+"?r=tx", http.StatusSeeOther)
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	http.Redirect(w, r, back+"?r=resuelto", http.StatusSeeOther)
}
