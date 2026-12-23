package web

// Trabajos de fondo desde Administración: `/admin/trabajos` los cuenta y `POST /admin/trabajos/reintentar` vuelve a poner en
// la cola los descartados. Sin argumentos ni texto de los errores: eso se lee en el servidor con «jighub admin colas».

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

const (
	jobsPath        = "/admin/trabajos"
	discardedListed = 50
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+jobsPath, s.adminOnly(s.adminJobsView))
		g.HandleFunc("POST "+jobsPath+"/reintentar", s.adminOnly(s.adminJobsRetry))
	})
	vbase.AuditLabels[audit.JobsRetried] = "Reintentó trabajos de fondo"
}

// SetJobsControl conecta las colas: las usan /admin y la API.
func (s *Server) SetJobsControl(c jobs.Control) {
	s.jobsControl = c
	s.api.SetJobsControl(c)
}

func plainText(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) adminJobsView(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	if s.jobsControl == nil {
		s.notFound(w, r)
		return
	}
	queues, err := s.jobsControl.Queues(r.Context())
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	discarded, err := s.jobsControl.Discarded(r.Context(), "", discardedListed)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	plainText(w)
	if len(queues) == 0 {
		fmt.Fprintln(w, "No hay trabajos pendientes ni descartados.")
	}
	for _, q := range queues {
		fmt.Fprintf(w, "cola %s, %s: %d, desde %s UTC\n", q.Queue, q.State, q.Jobs, q.Oldest.UTC().Format(time.DateTime))
	}
	if len(discarded) > 0 {
		fmt.Fprintf(w, "\nÚltimos descartados (hasta %d):\n", discardedListed)
		for _, d := range discarded {
			fmt.Fprintf(w, "%d  %s, %d intentos, %s UTC\n", d.ID, d.Kind, d.Attempts, d.Finalized.UTC().Format(time.DateTime))
		}
	}
}

func (s *Server) adminJobsRetry(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if s.jobsControl == nil {
		s.notFound(w, r)
		return
	}
	kind := r.PostFormValue("tipo")
	retried, failed, err := s.jobsControl.Retry(r.Context(), kind)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	ev := audit.Event{Action: audit.JobsRetried, ResourceKind: "instance", ResourceID: "trabajos", IP: c.IP,
		Detail: map[string]any{"reintentados": retried, "fallidos": failed}}
	if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
		slog.WarnContext(r.Context(), "reintentar trabajos: no se pudo anotar", "error", err)
	}
	plainText(w)
	fmt.Fprintf(w, "Trabajos puestos otra vez en la cola: %d\n", retried)
	if failed > 0 {
		fmt.Fprintf(w, "No se pudieron reintentar: %d\n", failed)
	}
}
