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
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Tropiezos: los errores que jig devolvió a los agentes, agrupados por jig (`cuts`). Enseñan rutas y mensajes, así que son de los
// miembros; marcar uno como resuelto es de quien mantiene el proyecto.

var tropiezoFlash = map[string]idioma.Texto{
	"resuelto": textos.EnjambreAccesoTropiezoMarcado,
	"tx":       textos.EnjambreAccesoTropiezoTx,
	"nodisp":   textos.EnjambreAccesoTropiezoNoDisponible,
}

// cutBeyond dice si jig no deja marcar el tropiezo desde este proyecto: por red jighub pide `project:<nombre>:land` para
// `cuts_resolve`, y con ese alcance jig solo marca el que se da entero en él. Por el socket no hay alcances.
func cutBeyond(c jigd.Cut, project string, byNetwork bool) bool {
	return byNetwork && !c.OnlyIn(project)
}

// canResolveCut dice si la persona mantiene todos los proyectos en los que se da el tropiezo: resolverlo vale para todos.
func (s *Server) canResolveCut(ctx context.Context, ref vbase.ProjectRef, u *store.User, c jigd.Cut, maintains func(context.Context, map[string]int) bool) bool {
	return u != nil && s.can(ctx, u, authz.ProjectSettings, ref) && maintains(ctx, c.Projects)
}

func (s *Server) tropiezoView(ctx context.Context, ref vbase.ProjectRef, u *store.User, c jigd.Cut, maintains func(context.Context, map[string]int) bool) vbase.Tropiezo {
	name := ref.Project.JigdProject
	t := vbase.Tropiezo{ID: c.ID, Op: c.Op, Code: c.Code, Message: c.Message, Here: c.Projects[name], Total: c.Count, Last: time.UnixMilli(c.LastMs), Reopened: c.State == "reabierto"}
	if c.State == "resuelto" {
		t.Resolved = c.Resolved
	} else {
		may, beyond := s.canResolveCut(ctx, ref, u, c, maintains), cutBeyond(c, name, s.jd.ByNetwork())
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
		ex := vbase.TropiezoEjemplo{Message: e.Message, At: time.UnixMilli(e.Ms)}
		if e.Agent != nil {
			ex.Agent = *e.Agent
			add(ex.Agent)
		}
		t.Examples = append(t.Examples, ex)
	}
	return t
}

func (s *Server) cutsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "enjambre", textos.EnjambreAccesoTropiezos.T(ctx), vbase.Crumb{Label: textos.BarraEnjambre.T(ctx), Href: ref.Base() + "/enjambre"}, vbase.Crumb{Label: textos.EnjambreAccesoTropiezos.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vbase.TropiezosVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), Tip: pg.Status.Tip, Flash: tropiezoFlash[r.URL.Query().Get("r")].T(ctx)}
	if !vm.Outsider {
		cuts, total, err := s.jd.Cuts(ctx, ref.Project.JigdProject, "all", "")
		switch {
		case jigd.CutsRefused(err):
			slog.Warn("tropiezos: jig no los entrega", "proyecto", ref.Project.Slug, "error", err)
			vm.Hidden = true
		case err != nil:
			s.jigdFail(w, r, err)
			return
		}
		vm.Total = total
		maintains := s.authz.Maintains(actorOf(u))
		for _, c := range cuts {
			t := s.tropiezoView(ctx, ref, u, c, maintains)
			if t.Resolved != nil {
				vm.Resueltos = append(vm.Resueltos, t)
			} else {
				vm.Abiertos = append(vm.Abiertos, t)
			}
		}
	}
	s.render(w, r, http.StatusOK, vbase.CutsPageView(vm))
}

func (s *Server) resolveCut(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	back := ref.Base() + "/enjambre/tropiezos"
	deny := func() {
		s.fail(w, r, http.StatusForbidden, textos.EnjambreAccesoNoPuedesMarcar.T(ctx), textos.EnjambreAccesoLoMarcaQuien.T(ctx))
	}
	if u == nil || !s.isMember(ctx, p, u) || !s.can(ctx, u, authz.ProjectSettings, ref) {
		deny()
		return
	}
	// El tropiezo tiene que ser de este proyecto: el registro de jig es común a todos.
	id := r.PathValue("id")
	cuts, _, err := s.jd.Cuts(ctx, p.JigdProject, "all", id)
	if jigd.CutsRefused(err) {
		http.Redirect(w, r, back+"?r=nodisp", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if len(cuts) != 1 || cuts[0].Projects[p.JigdProject] == 0 {
		s.fail(w, r, http.StatusNotFound, textos.EnjambreAccesoNoExisteTropiezo.T(ctx), textos.EnjambreAccesoTropiezoDescartado.T(ctx))
		return
	}
	if !s.canResolveCut(ctx, ref, u, cuts[0], s.authz.Maintains(actorOf(u))) {
		deny()
		return
	}
	if cutBeyond(cuts[0], p.JigdProject, s.jd.ByNetwork()) {
		s.fail(w, r, http.StatusForbidden, textos.EnjambreAccesoNoSeMarcaAqui.T(ctx), textos.EnjambreAccesoTropiezoFuera.T(ctx))
		return
	}
	tx, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("tx")), "@"), 10, 64)
	if err != nil || tx == 0 || s.jd.PastTip(r.Context(), p.JigdProject, tx) {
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
		if jigd.CutsRefused(err) {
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
