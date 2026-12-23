package web

// «Borrados restaurados» en la administración. Restaurar un respaldo anterior puede traer de vuelta proyectos borrados del todo
// después de él. Al arrancar quedan cerrados (closeRestored); aquí quien administra ve cuáles son y decide: borrarlos otra vez o
// salvar uno. Nada se borra sin esa confirmación. La lista de lo eliminado (internal/purgados) los reconoce por identificador.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/onboarding"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const restoredPath = "/admin/borrados-restaurados"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET "+restoredPath, s.adminOnly(s.adminRestored))
		g.HandleFunc("POST "+restoredPath+"/borrar", s.adminOnly(s.adminRestoredDelete))
		g.HandleFunc("POST "+restoredPath+"/salvar", s.adminOnly(s.adminRestoredKeep))
	})
}

// restoredProject es un proyecto borrado del todo del que hoy queda algo.
type restoredProject struct {
	Gone    purgados.GoneProject
	Row     *store.ListRestoreClosedProjectsRow // nil: en la base no está
	JigName string                              // «»: jig no tiene nada con ese identificador
}

// Name es cómo se le enseña a quien administra.
func (p restoredProject) Name() string {
	switch {
	case p.Row != nil:
		return p.Row.OrgSlug + "/" + p.Row.Slug
	case p.JigName != "":
		return p.JigName
	}
	return p.Gone.Project.String()
}

// Where dice qué volvió.
func (p restoredProject) Where() string {
	var out []string
	if p.Row != nil {
		out = append(out, "en jighub")
	}
	if p.JigName != "" {
		out = append(out, "en jig como «"+p.JigName+"»")
	}
	return strings.Join(out, " y ")
}

// AdminRestoredVM es la lista y, con Confirm, la confirmación de borrar los marcados.
type AdminRestoredVM struct {
	Page
	Rows       []restoredProject
	Confirm    bool
	JigDown    bool
	Quarantine []QuarantineRow // lo demás que ha vuelto y está apartado (cuarentena.go)
}

// restoredDeleted es lo que está por decidir: borrado, sin salvar y con su fila o su proyecto de jig presentes.
func (s *Server) restoredDeleted(ctx context.Context) (out []restoredProject, jigDown bool, err error) {
	if s.conv.Purged == nil {
		return nil, false, nil
	}
	entries, _, err := s.conv.Purged.Read()
	if err != nil {
		return nil, false, err
	}
	closed, err := s.q.ListRestoreClosedProjects(ctx)
	if err != nil {
		return nil, false, err
	}
	gone := purgados.Projects(entries)
	if len(gone) == 0 {
		return nil, false, nil
	}
	_, ids, err := s.jd.ProjectIDs(ctx)
	if err != nil {
		slog.WarnContext(ctx, "borrados restaurados: jig no contesta", "error", err)
		jigDown = true
	}
	name := map[string]string{}
	for n, id := range ids {
		name[id] = n
	}
	saved := map[string]bool{}
	for _, g := range gone {
		if g.KeptBy != "" && g.JigID != "" {
			saved[g.JigID] = true
		}
	}
	for _, g := range gone {
		if g.KeptBy != "" {
			continue
		}
		p := restoredProject{Gone: g}
		if i := slices.IndexFunc(closed, func(r store.ListRestoreClosedProjectsRow) bool { return r.ID == g.Project }); i >= 0 {
			p.Row = &closed[i]
		}
		if n := name[g.JigID]; g.JigID != "" && n != "" && !saved[g.JigID] {
			// Si otra fila sigue siendo de ese proyecto de jig, no es de este borrado.
			used := false
			if p.Row == nil {
				if used, err = s.q.ProjectHasJigID(ctx, g.JigID); err != nil {
					return nil, false, err
				}
			}
			if !used {
				p.JigName = n
			}
		}
		if p.Row != nil || p.JigName != "" {
			out = append(out, p)
		}
	}
	return out, jigDown, nil
}

func (s *Server) renderRestored(w http.ResponseWriter, r *http.Request, u store.User, vm AdminRestoredVM) {
	vm.Page = s.adminPage(w, r, u, "Borrados restaurados", "Borrados restaurados")
	s.render(w, r, http.StatusOK, adminRestoredPage(vm))
}

func restoredContext(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "decidir sobre los proyectos borrados que un respaldo trajo de vuelta")
}

func (s *Server) adminRestored(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	ctx := restoredContext(r.Context())
	rows, jigDown, err := s.restoredDeleted(ctx)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	apart, err := s.quarantined(ctx)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	s.renderRestored(w, r, u, AdminRestoredVM{Rows: rows, JigDown: jigDown, Quarantine: apart})
}

// adminRestoredDelete borra los marcados. La primera vez enseña cuáles son y pide confirmarlo.
func (s *Server) adminRestoredDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := restoredContext(r.Context())
	rows, jigDown, err := s.restoredDeleted(ctx)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	rows = slices.DeleteFunc(rows, func(p restoredProject) bool { return !slices.Contains(r.PostForm["id"], p.Gone.Project.String()) })
	if len(rows) == 0 {
		s.finish(w, r, restoredPath, errString("Marca qué proyectos borrar."), "")
		return
	}
	if formVal(r, "confirmar") != "si" {
		s.renderRestored(w, r, u, AdminRestoredVM{Rows: rows, JigDown: jigDown, Confirm: true})
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no corta el borrado a medias
	// Primero las filas: con el nombre en duda jig no deja borrarlo. Si jig falla, sigue en esta lista y sin fila nadie entra.
	for _, p := range rows {
		ev := audit.Event{Action: onboarding.ActProjectDeleted, ResourceKind: "project", ResourceID: p.Gone.Project.String(), IP: c.IP,
			Detail: map[string]any{"motivo": "lo trajo de vuelta un respaldo restaurado", "proyecto": p.Name()}}
		octx := ctx
		if p.Row != nil {
			octx, ev.OrgID, ev.ResourceID = rls.WithOrg(ctx, p.Row.OrgID), &p.Row.OrgID, p.Row.Slug
			if _, err := s.q.ReapplyDeleteProject(octx, p.Row.ID); err != nil {
				s.adminFail(w, r, err)
				return
			}
		}
		if err := audit.Write(octx, s.q, ev.By(c.Actor)); err != nil {
			slog.ErrorContext(ctx, "auditoría: no se pudo registrar", "acción", onboarding.ActProjectDeleted, "error", err)
		}
	}
	s.accounts.RefreshHeld(ctx)
	s.forgetJig()
	var problems []string
	for _, p := range rows {
		s.removeProjectFiles(p.Gone.Project)
		if p.JigName == "" || s.onb == nil {
			continue
		}
		kept, err := s.onb.DeleteRestoredInJig(ctx, p.Gone)
		if err != nil {
			slog.WarnContext(ctx, "borrados restaurados: no se pudo borrar en jig", "proyecto_de_jig", p.JigName, "error", err)
			kept = "jig falló; vuelve a intentarlo desde esta lista"
		}
		if kept != "" {
			problems = append(problems, p.JigName+" ("+kept+")")
		}
	}
	if len(problems) > 0 {
		err = errString("Borrado en jighub, pero no en jig: " + strings.Join(problems, "; ") + ".")
	} else if jigDown {
		err = errString("Borrado en jighub. jig no contestaba: vuelve a mirar esta lista cuando conteste.")
	}
	s.finish(w, r, restoredPath, err, "Borrado otra vez.")
}

// adminRestoredKeep salva uno: queda en la lista y en la auditoría quién fue, y el proyecto sigue privado.
func (s *Server) adminRestoredKeep(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := restoredContext(r.Context())
	rows, _, err := s.restoredDeleted(ctx)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	i := slices.IndexFunc(rows, func(p restoredProject) bool { return p.Gone.Project.String() == formVal(r, "id") })
	if i < 0 {
		s.notFound(w, r)
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	p := rows[i]
	ev := audit.Event{Action: audit.ProjectRestoreKept, ResourceKind: "project", ResourceID: p.Gone.Project.String(), IP: c.IP,
		Detail: map[string]any{"salvado_por": u.Handle}}
	if p.Row != nil {
		ctx, ev.OrgID, ev.ResourceID = rls.WithOrg(ctx, p.Row.OrgID), &p.Row.OrgID, p.Row.Slug
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if p.Row != nil {
			if _, err := q.ReopenRestoredProject(ctx, p.Row.ID); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, q, ev.By(c.Actor)); err != nil {
			return err
		}
		return s.conv.Purged.Record(ctx, q, purgados.Entry{At: time.Now().UTC(), Kind: purgados.ProjectKept, Project: p.Gone.Project, From: p.Gone.At, By: u.Handle})
	})
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	if p.Row != nil { // levanta la duda si jig tiene el mismo proyecto; si tiene otro, se queda en duda
		if err := s.accounts.CheckJigIdentity(context.WithoutCancel(ctx), p.Row.JigdProject); err != nil {
			slog.WarnContext(ctx, "borrados restaurados: no se pudo comparar con jig", "proyecto_de_jig", p.Row.JigdProject, "error", err)
		}
	}
	s.accounts.RefreshHeld(context.WithoutCancel(ctx))
	s.forgetJig()
	s.finish(w, r, restoredPath, nil, "Salvado: "+p.Name()+" sigue, privado.")
}
