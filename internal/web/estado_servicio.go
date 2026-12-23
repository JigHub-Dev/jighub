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
	"jighub/internal/store"
)

// Estado del servicio: la página pública (/estado-del-servicio) y su administración (/admin/estado). En la nube nace
// publicada; en una instalación propia nace apagada, porque es de una empresa, y la enciende quien administra.

const (
	statusPath      = "/estado-del-servicio"
	statusAdminPath = "/admin/estado"
)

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
		g.HandleFunc("GET "+statusPath, h.public)
		g.HandleFunc("GET "+statusAdminPath, s.adminOnly(h.admin))
		g.HandleFunc("POST "+statusAdminPath+"/visibilidad", s.adminOnly(h.publish))
		g.HandleFunc("POST "+statusAdminPath+"/incidentes", s.adminOnly(h.open))
		g.HandleFunc("POST "+statusAdminPath+"/incidentes/{id}", s.adminOnly(h.note))
	})
	for k, v := range map[string]string{
		audit.StatusPageChanged:     "Publicó o retiró la página de estado del servicio",
		audit.StatusIncidentOpened:  "Abrió un incidente del servicio",
		audit.StatusIncidentUpdated: "Actualizó un incidente del servicio",
		audit.StatusIncidentClosed:  "Cerró un incidente del servicio",
	} {
		auditLabels[k] = v
	}
}

type statusHandlers struct {
	s     *Server
	board *estado.Board
}

// ServiceStatusVM es la página pública.
type ServiceStatusVM struct {
	Page
	Snap estado.Snapshot
	Mail bool // se ofrece el aviso por correo (estado_seguir.go)
}

// ServiceStatusAdminVM es la pantalla de administración.
type ServiceStatusAdminVM struct {
	Page
	Public     bool
	Parts      []estado.Part
	Open, Past []estado.Incident
	Followers  int // direcciones apuntadas al aviso por correo; la lista no se enseña
}

// statusHeadline resume la foto: su color y la frase.
func statusHeadline(st estado.Snapshot) (kind, text string) {
	switch n := len(st.Open); {
	case n == 1:
		return "aviso", "Hay un incidente abierto"
	case n > 1:
		return "aviso", "Hay " + itoaN(n) + " incidentes abiertos"
	}
	for _, p := range st.Parts {
		if !p.OK {
			return "peligro", "Algo no está respondiendo"
		}
	}
	return "ok", "Todo funciona"
}

// statusPart es cómo está una parte: no responde, responde con un incidente abierto o funciona.
func statusPart(p estado.Part, open []estado.Incident) (kind, text string) {
	if !p.OK {
		return "peligro", "No responde"
	}
	for _, in := range open {
		if in.Part == p.Key {
			return "aviso", "Con un incidente abierto"
		}
	}
	return "ok", "Funciona"
}

func (h statusHandlers) public(w http.ResponseWriter, r *http.Request) {
	st := h.board.Snapshot(r.Context())
	if !st.Public {
		h.s.notFound(w, r)
		return
	}
	vm := ServiceStatusVM{Page: Page{Title: "Estado del servicio", Visitante: true}, Snap: st, Mail: h.s.statusMail()}
	if u, ok := h.s.currentUser(r); ok {
		vm.Page.User, vm.Page.Visitante = &u, false
	}
	h.s.render(w, r, http.StatusOK, statusPage(vm))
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
		h.s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el estado del servicio", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	vm := ServiceStatusAdminVM{Page: h.s.adminPage(w, r, u, "Estado del servicio", "Estado"), Public: public, Parts: h.board.Snapshot(r.Context()).Parts, Open: open, Past: past, Followers: followers}
	h.s.render(w, r, http.StatusOK, adminStatusPage(vm))
}

func (h statusHandlers) done(w http.ResponseWriter, r *http.Request, err error, msg string) {
	h.board.Invalidate()
	h.s.finish(w, r, statusAdminPath, err, msg)
}

func (h statusHandlers) publish(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !h.s.formOrFail(w, r) {
		return
	}
	public := r.PostFormValue("publicar") == "1"
	msg := "La página de estado dejó de estar publicada."
	if public {
		msg = "La página de estado está publicada."
	}
	h.done(w, r, h.s.accounts.SetStatusPage(r.Context(), c, public), msg)
}

func (h statusHandlers) open(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !h.s.formOrFail(w, r) {
		return
	}
	err := h.s.accounts.OpenIncident(r.Context(), c, r.PostFormValue("titulo"), r.PostFormValue("parte"), r.PostFormValue("texto"))
	h.done(w, r, err, "Incidente abierto.")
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
	msg := "Actualización publicada."
	if closing {
		msg = "Incidente cerrado."
	}
	h.done(w, r, h.s.accounts.NoteIncident(r.Context(), c, id, r.PostFormValue("texto"), closing), msg)
}
