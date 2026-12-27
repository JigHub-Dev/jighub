package web

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/config"
	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Estado del servicio: la página pública (/estado-del-servicio) y su administración (/admin/estado). En la nube nace
// publicada; en una instalación propia nace apagada, porque es de una empresa, y la enciende quien administra.

func init() {
	reserved["estado-del-servicio"] = true
	rlsNone["estado-del-servicio"] = true // solo tablas de la instalación: ajustes e incidentes
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		h := statusHandlers{s: s, board: estado.New(s.pool, estado.Probes{
			DB:   func(ctx context.Context) error { return s.pool.Ping(ctx) },
			Code: func(ctx context.Context) error { return s.jd.Call(ctx, "ping", nil, nil) },
			Jobs: func() (bool, bool) {
				if s.queueUp == nil {
					return false, false
				}
				return s.queueUp(), true
			},
		}, s.cfg.Mode == config.ModeCloud)}
		s.api.SetServiceStatus(api.ServiceStatusTools{Board: h.board, Followers: func(ctx context.Context) (int, error) {
			return estado.Followers(ctx, s.pool)
		}}) // /api/v1/instance/status-page
		g.HandleFunc("GET "+vbase.StatusPath, h.public)
		g.HandleFunc("GET "+vbase.StatusAdminPath, s.adminOnly(h.admin))
		g.HandleFunc("POST "+vbase.StatusAdminPath+"/visibilidad", s.adminOnly(h.publish))
		g.HandleFunc("POST "+vbase.StatusAdminPath+"/incidentes", s.adminOnly(h.open))
		g.HandleFunc("POST "+vbase.StatusAdminPath+"/incidentes/{id}", s.adminOnly(h.note))
	})
	for k, v := range map[string]string{
		audit.StatusPageChanged:     textos.ComunidadPortalEstadoAuditPagina.En(idioma.ES),
		audit.StatusIncidentOpened:  textos.ComunidadPortalEstadoAuditAbierto.En(idioma.ES),
		audit.StatusIncidentUpdated: textos.ComunidadPortalEstadoAuditActualizado.En(idioma.ES),
		audit.StatusIncidentClosed:  textos.ComunidadPortalEstadoAuditCerrado.En(idioma.ES),
	} {
		vbase.AuditLabels[k] = v
	}
}

type statusHandlers struct {
	s     *Server
	board *estado.Board
}

func (h statusHandlers) public(w http.ResponseWriter, r *http.Request) {
	st := h.board.Snapshot(r.Context())
	if !st.Public {
		h.s.notFound(w, r)
		return
	}
	vm := vbase.ServiceStatusVM{Page: vbase.Page{Title: textos.ComunidadPortalEstadoTitulo.T(r.Context()), Visitante: true}, Snap: st, Mail: h.s.statusMail()}
	if u, ok := h.s.currentUser(r); ok {
		vm.Page.User, vm.Page.Visitante = &u, false
	}
	h.s.render(w, r, http.StatusOK, vbase.StatusPage(vm))
}

func (h statusHandlers) admin(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	// Lo que se administra se lee al momento; solo las comprobaciones salen de la caché.
	public, err := h.board.Public(r.Context())
	var open, past []estado.Incident
	if err == nil {
		open, past, err = h.board.Incidents(r.Context())
	}
	var followers int
	if err == nil {
		followers, err = estado.Followers(r.Context(), h.s.pool)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "administración: estado del servicio", "error", err)
		h.s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEstadoNoLeido.T(r.Context()), textos.ComunidadPortalEstadoRegistro.T(r.Context()))
		return
	}
	vm := vbase.ServiceStatusAdminVM{Page: h.s.adminPage(w, r, u, textos.ComunidadPortalEstadoTitulo.T(r.Context()), textos.ComunEstado.T(r.Context())), Public: public, Parts: h.board.Snapshot(r.Context()).Parts, Open: open, Past: past, Followers: followers}
	h.s.render(w, r, http.StatusOK, vbase.AdminStatusPage(vm))
}

func (h statusHandlers) done(w http.ResponseWriter, r *http.Request, err error, msg string) {
	h.board.Invalidate()
	h.s.finish(w, r, vbase.StatusAdminPath, err, msg)
}

func (h statusHandlers) publish(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !h.s.formOrFail(w, r) {
		return
	}
	public := r.PostFormValue("publicar") == "1"
	msg := textos.ComunidadPortalEstadoDespublicada.T(r.Context())
	if public {
		msg = textos.ComunidadPortalEstadoPublicada.T(r.Context())
	}
	h.done(w, r, h.s.accounts.SetStatusPage(r.Context(), c, public), msg)
}

func (h statusHandlers) open(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !h.s.formOrFail(w, r) {
		return
	}
	err := h.s.accounts.OpenIncident(r.Context(), c, r.PostFormValue("titulo"), r.PostFormValue("parte"), r.PostFormValue("texto"))
	h.done(w, r, err, textos.ComunidadPortalEstadoAbierto.T(r.Context()))
}

func (h statusHandlers) note(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		h.s.notFound(w, r)
		return
	}
	if !h.s.formOrFail(w, r) {
		return
	}
	closing := r.PostFormValue("accion") == "cerrar"
	msg := textos.ComunidadPortalEstadoActualizacion.T(r.Context())
	if closing {
		msg = textos.ComunidadPortalEstadoCerrado.T(r.Context())
	}
	h.done(w, r, h.s.accounts.NoteIncident(r.Context(), c, id, r.PostFormValue("texto"), closing), msg)
}
