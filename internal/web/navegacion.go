package web

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// withNav deja en el contexto de dónde salen los datos vivos de la cabecera de un proyecto; solo se leen si la página la pinta.
func (s *Server) withNav(r *http.Request, p store.Project) *http.Request {
	read := func(ctx context.Context) map[string]string { return s.navData(ctx, p) }
	return r.WithContext(context.WithValue(r.Context(), vbase.CtxNav{}, read))
}

// navData son las cifras de las pestañas. Lo que no se puede leer no sale.
func (s *Server) navData(ctx context.Context, p store.Project) map[string]string {
	d := s.navStatus(ctx, p)
	s.navCounts(ctx, p, d)
	return d
}

// navStatus es lo de las pestañas que sale de jig.
func (s *Server) navStatus(ctx context.Context, p store.Project) map[string]string {
	d := map[string]string{}
	if st, err := s.loadStatus(ctx, p); err == nil {
		d["tronco"] = "@" + strconv.FormatUint(st.Tip, 10)
		if st.Green > 0 {
			d["verde"] = "@" + strconv.FormatUint(st.Green, 10)
		}
		if st.Busy > 0 {
			d["enjambre"] = strconv.Itoa(st.Busy)
		}
	}
	if s.codeIsFront(jigd.WithTrunk(ctx, ""), p) {
		d["portada"] = "codigo"
	}
	return d
}

// navCounts pone en d las cifras que salen de la base.
func (s *Server) navCounts(ctx context.Context, p store.Project, d map[string]string) {
	_ = db.Juntas(ctx, func(ctx context.Context) error {
		if rows, err := s.q.CountIssues(ctx, p.ID); err == nil {
			d["issues"] = "0"
			for _, c := range rows {
				if c.State == "open" {
					d["issues"] = strconv.FormatInt(c.N, 10)
				}
			}
		}
		return nil
	}, func(ctx context.Context) error {
		if rows, err := s.q.CountProposals(ctx, p.ID); err == nil {
			d["propuestas"] = "0"
			for _, c := range rows {
				if c.State == "open" {
					d["propuestas"] = strconv.FormatInt(c.N, 10)
				}
			}
		}
		return nil
	})
}

// codeIsFront dice si la portada del proyecto es el código: no hay README en la raíz de la punta de `principal`. Se lee de la
// punta en cada página (el árbol de un @N no cambia), sin ajuste ni memoria propia que se quede vieja.
func (s *Server) codeIsFront(ctx context.Context, p store.Project) bool {
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return false
	}
	if st.Tip == 0 {
		return true
	}
	head, err := s.folderHead(ctx, p, st.Tip, "")
	if err != nil {
		return false
	}
	name, err := s.folderReadme(ctx, p, st.Tip, "", head)
	return err == nil && name == ""
}

// projectCounters refresca en vivo las cifras de la cabecera de un proyecto, cuando el flujo de la página avisa de un cambio.
func (s *Server) projectCounters(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.render(w, r, http.StatusOK, vbase.CountersSwap(s.navData(r.Context(), ref.Project), u != nil))
}

// inboxCounter es lo mismo fuera de un proyecto: solo los avisos nuevos.
func (s *Server) inboxCounter(w http.ResponseWriter, r *http.Request, _ store.User) {
	s.render(w, r, http.StatusOK, vbase.CountersSwap(nil, true))
}

// switcherCap es lo más que enseña el selector de una vez; el resto se busca escribiendo, y se dice cuántos quedan fuera.
const switcherCap = 50

// orgsOf lee de una vez las organizaciones de esos proyectos (la de la instalación ya se tiene).
func (s *Server) orgsOf(ctx context.Context, ps []store.Project) (map[uuid.UUID]store.Organization, error) {
	orgs := map[uuid.UUID]store.Organization{s.org.ID: s.org}
	var ids []uuid.UUID
	asked := map[uuid.UUID]bool{s.org.ID: true}
	for _, p := range ps {
		if !asked[p.OrgID] {
			asked[p.OrgID] = true
			ids = append(ids, p.OrgID)
		}
	}
	if len(ids) == 0 {
		return orgs, nil
	}
	rows, err := s.q.ListOrgsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, o := range rows {
		orgs[o.ID] = o
	}
	return orgs, nil
}

// projectSwitcher es la lista del selector de proyecto: de lo que quien mira puede ver, lo que coincide con `q`.
func (s *Server) projectSwitcher(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var up *store.User
	if u, ok := s.currentUser(r); ok {
		up = &u
	}
	projects, err := s.authz.VisibleProjects(ctx, actorOf(up))
	if err != nil {
		http.Error(w, textos.ProyectoVariosNoLeerProyectosCorto.T(ctx), http.StatusInternalServerError)
		return
	}
	orgs, err := s.orgsOf(ctx, projects)
	if err != nil {
		http.Error(w, textos.ProyectoVariosNoLeerProyectosCorto.T(ctx), http.StatusInternalServerError)
		return
	}
	here := ""
	if u, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil {
		here = u.Path
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var refs []vbase.ProjectRef
	for _, p := range projects {
		org, ok := orgs[p.OrgID]
		if ok && strings.Contains(strings.ToLower(org.Slug+"/"+p.Slug), q) {
			refs = append(refs, vbase.ProjectRef{Org: org, Project: p})
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].Org.Slug+"/"+refs[i].Project.Slug < refs[j].Org.Slug+"/"+refs[j].Project.Slug
	})
	rest := max(len(refs)-switcherCap, 0)
	var items []vbase.SwitchItem
	for _, ref := range refs[:len(refs)-rest] {
		it := vbase.SwitchItem{Href: ref.Base(), Owner: ref.Org.Slug, Name: ref.Project.Slug, Current: here == ref.Base() || strings.HasPrefix(here, ref.Base()+"/")}
		if st, err := s.loadStatus(ctx, ref.Project); err == nil {
			it.Tip, it.Green = st.Tip, st.Green
		}
		items = append(items, it)
	}
	s.render(w, r, http.StatusOK, vbase.SwitcherList(items, q, rest))
}

// redNow dice si la última corrida que falló sigue valiendo: si el @verde de jig ya cubre su @N (se revirtió al culpable, o
// era una corrida de búsqueda sobre un punto anterior), ese rojo es historia.
func redNow(g community.Green, green uint64) bool {
	return g.Known && community.RedStands(g.OK, uint64(g.Tip), green)
}

// codeHealth es el estado de las pruebas que la página de Código dice junto al selector.
func (s *Server) codeHealth(ctx context.Context, ref vbase.ProjectRef, st vbase.Status) vbase.CodeHealth {
	h := vbase.CodeHealth{Base: ref.Base(), Kind: "neutro", Head: textos.ProyectoVariosSinPruebas.T(ctx), Green: st.Green, Unverified: st.Unverified, Verifying: st.Verifying}
	g, err := s.com.GreenOf(ctx, ref.Project.ID)
	switch {
	case st.Incident:
		h.Kind, h.Head = "peligro", textos.ProyectoVariosIncidenteAbierto.T(ctx)
	case err == nil && redNow(g, st.Green):
		h.Kind, h.Head = "peligro", textos.ProyectoVariosEnRojo.T(ctx)
	case st.PendienteSinRunner():
		h.Head = textos.ProyectoVariosNoHayRunner.T(ctx)
		if st.SinConexion {
			h.Head = textos.ProyectoVariosNoConectarMaquinas.T(ctx)
		}
	case st.Green > 0:
		h.Kind, h.Head = "ok", textos.ProyectoVariosVerde.T(ctx)
	case st.Declared > 0 && st.Unverified == 0:
		h.Head = textos.ProyectoVariosHistoriaDeclarada.T(ctx)
	}
	return h
}
