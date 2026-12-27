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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET "+vbase.RestoredPath, s.adminOnly(s.adminRestored))
		g.HandleFunc("POST "+vbase.RestoredPath+"/borrar", s.adminOnly(s.adminRestoredDelete))
		g.HandleFunc("POST "+vbase.RestoredPath+"/salvar", s.adminOnly(s.adminRestoredKeep))
	})
}

// restoredDeleted es lo que está por decidir: borrado, sin salvar y con su fila o su proyecto de jig presentes.
func (s *Server) restoredDeleted(ctx context.Context) (out []vcuentas.RestoredProject, jigDown bool, err error) {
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
		p := vcuentas.RestoredProject{Gone: g}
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

func (s *Server) renderRestored(w http.ResponseWriter, r *http.Request, u store.User, vm vcuentas.AdminRestoredVM) {
	title := textos.CuentasDatosBorradosRestaurados.T(r.Context())
	vm.Page = s.adminPage(w, r, u, title, title)
	s.render(w, r, http.StatusOK, vcuentas.AdminRestoredPage(vm))
}

func restoredContext(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "decidir sobre los proyectos borrados que un respaldo trajo de vuelta") // idioma: no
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
	s.renderRestored(w, r, u, vcuentas.AdminRestoredVM{Rows: rows, JigDown: jigDown, Quarantine: apart})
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
	rows = slices.DeleteFunc(rows, func(p vcuentas.RestoredProject) bool {
		return !slices.Contains(r.PostForm["id"], p.Gone.Project.String())
	})
	if len(rows) == 0 {
		s.finish(w, r, vbase.RestoredPath, errString(textos.CuentasDatosMarcaCualesBorrar.T(r.Context())), "")
		return
	}
	if formVal(r, "confirmar") != "si" {
		s.renderRestored(w, r, u, vcuentas.AdminRestoredVM{Rows: rows, JigDown: jigDown, Confirm: true})
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no corta el borrado a medias
	// Primero las filas: con el nombre en duda jig no deja borrarlo. Si jig falla, sigue en esta lista y sin fila nadie entra.
	for _, p := range rows {
		ev := audit.Event{Action: onboarding.ActProjectDeleted, ResourceKind: "project", ResourceID: p.Gone.Project.String(), IP: c.IP,
			Detail: map[string]any{"motivo": "lo trajo de vuelta un respaldo restaurado", "proyecto": p.Name()}} // idioma: no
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
			kept = textos.CuentasDatosJigFallo.T(r.Context())
		}
		if kept != "" {
			problems = append(problems, p.JigName+" ("+kept+")")
		}
	}
	if len(problems) > 0 {
		err = errString(textos.CuentasDatosBorradoNoEnJig.T(r.Context(), strings.Join(problems, "; ")))
	} else if jigDown {
		err = errString(textos.CuentasDatosBorradoJigCaido.T(r.Context()))
	}
	s.finish(w, r, vbase.RestoredPath, err, textos.CuentasDatosBorradoOtraVez.T(r.Context()))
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
	i := slices.IndexFunc(rows, func(p vcuentas.RestoredProject) bool { return p.Gone.Project.String() == formVal(r, "id") })
	if i < 0 {
		s.notFound(w, r)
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
	s.finish(w, r, vbase.RestoredPath, nil, textos.CuentasDatosSalvado.T(r.Context(), p.Name()))
}
