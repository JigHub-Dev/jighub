package web

// Borrado programado de un proyecto (internal/onboarding/borrado_programado.go): la página donde se programa y se cancela, y
// lo que llama el trabajo de la cola cuando vence el plazo.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// «/ajustes/borrado» ya es la del texto eliminado (borrado.go).
const deletionPath = "/ajustes/borrado-programado"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}"+deletionPath, s.project(s.deletionPage))
		p.HandleFunc("POST /{org}/{proj}"+deletionPath, s.project(s.deletionPost))
	})
	auditLabels[onboarding.ActDeletionScheduled] = "Programó el borrado del proyecto"
	auditLabels[onboarding.ActDeletionCancelled] = "Se canceló el borrado programado del proyecto"
}

// DeletionVM es la página del borrado programado.
type DeletionVM struct {
	ProjectSettingsVM
	Pending     *onboarding.ScheduledDeletion
	CanSchedule bool
	CanCancel   bool
	JigID       string
	Days        int
}

func (s *Server) deletionPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "avanzado", "Borrado programado")
	if !ok || !s.onbReady(w, r) {
		return
	}
	pending, err := s.onb.PendingDeletion(r.Context(), ref.Project)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el borrado programado", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	res := authz.ProjectRes(ref.Project)
	vm := DeletionVM{ProjectSettingsVM: base, Pending: pending, Days: int(onboarding.DeletionGrace / (24 * time.Hour)),
		CanSchedule: s.authz.Can(r.Context(), c.Actor, authz.ProjectDelete, res),
		CanCancel:   s.authz.Can(r.Context(), c.Actor, authz.ProjectArchive, res)}
	if pending == nil && vm.CanSchedule {
		vm.JigID = s.seenJigID(r.Context(), ref.Project)
	}
	s.render(w, r, http.StatusOK, deletionView(vm))
}

func (s *Server) deletionPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	back := ref.Base() + deletionPath
	if formVal(r, "accion") == "cancelar" {
		err := s.onb.CancelDelete(r.Context(), c, ref.Project)
		s.finish(w, r, back, err, "Borrado cancelado.")
		return
	}
	at, err := s.onb.ScheduleDelete(r.Context(), c, ref.Project, formVal(r, "confirmar"), formVal(r, "jig_id"))
	msg := ""
	if err == nil {
		msg = "Borrado programado: el proyecto queda archivado y se borra el " + fechaHora(at) + "."
	}
	s.finish(w, r, back, err, msg)
}

type ctxDeletion struct{}

// withScheduledDeletion anota en la petición cuándo se borra el proyecto, para el aviso de la cabecera. Solo se pregunta por
// los archivados, que es como queda uno con el borrado programado.
func (s *Server) withScheduledDeletion(r *http.Request, p store.Project) *http.Request {
	if s.onb == nil || !p.ArchivedAt.Valid || r.Method != http.MethodGet {
		return r
	}
	d, err := s.onb.PendingDeletion(r.Context(), p)
	if err != nil {
		slog.WarnContext(r.Context(), "no se pudo leer el borrado programado", "proyecto", p.ID, "error", err)
	}
	if d == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), ctxDeletion{}, d.DeleteAt))
}

// deletionBanner es el aviso de la cabecera de un proyecto archivado; «se borra» solo si hay un borrado programado.
func deletionBanner(ctx context.Context) string {
	if at, ok := ctx.Value(ctxDeletion{}).(time.Time); ok {
		return "Este proyecto está archivado y se borrará el " + fechaHora(at) + "."
	}
	return "Este proyecto está archivado: es de solo lectura."
}

// markScheduledDeletions pone en los archivados de la lista la fecha en que se borran.
func (s *Server) markScheduledDeletions(ctx context.Context, items []ProjectItem) {
	if s.onb == nil {
		return
	}
	read := map[uuid.UUID]map[uuid.UUID]time.Time{}
	for i := range items {
		p := items[i].Ref.Project
		if !p.ArchivedAt.Valid { // programar un borrado archiva, y reabrir lo anula
			continue
		}
		dates, ok := read[p.OrgID]
		if !ok {
			var err error
			if dates, err = s.onb.PendingDeletions(ctx, p.OrgID); err != nil {
				slog.WarnContext(ctx, "no se pudieron leer los borrados programados", "org", p.OrgID, "error", err)
			}
			read[p.OrgID] = dates
		}
		items[i].DeletesAt = dates[p.ID]
	}
}

// RunScheduledDeletions cumple los borrados programados vencidos (jobs.DeletionRunner).
func (s *Server) RunScheduledDeletions(ctx context.Context) error {
	if s.onb == nil {
		return nil
	}
	n, err := s.onb.RunDueDeletions(ctx)
	if n > 0 {
		s.cache.drop("") // como al borrar a mano: lo guardado por nombre de jig no sale en un proyecto nuevo con el mismo nombre
	}
	return err
}
