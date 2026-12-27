package web

// «Dejar para después» en lo que espera por mí (internal/esperapormi): la lista y sus dos acciones. La pantalla la pone quien
// enseña la lista, con un formulario por fila: `ref` (Thing.Ref), `hasta` («1h», «manana», «semana») y `volver` (la ruta de
// esta instalación a la que se regresa).

import (
	"context"
	"errors"
	"net/http"
	"time"

	"jighub/internal/esperapormi"
	"jighub/internal/notify"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// waitingDesk es lo que espera por alguien, con las piezas de la web. VisibleProjects dice sobre qué proyectos preguntarle.
func (s *Server) waitingDesk() esperapormi.Service {
	return esperapormi.Service{Service: porrevisar.Service{Q: s.q, Props: s.props, Authz: s.authz, JD: s.jd, Tasks: s.TaskRuns(),
		Limits: s.agentLimits, Community: s.com}, Cache: s.waitingCounts}
}

// postponeWaiting es POST /por-revisar/posponer.
func (s *Server) postponeWaiting(w http.ResponseWriter, r *http.Request, u store.User) {
	until, known := notify.SnoozeAt(r.PostFormValue("hasta"), ui.Ahora())
	if !known {
		s.notFound(w, r)
		return
	}
	s.setWaitingLater(w, r, u, until, textos.EsperaPospuesta.T(r.Context()))
}

// wakeWaiting es POST /por-revisar/despertar.
func (s *Server) wakeWaiting(w http.ResponseWriter, r *http.Request, u store.User) {
	s.setWaitingLater(w, r, u, time.Time{}, textos.EsperaDeVuelta.T(r.Context()))
}

func (s *Server) setWaitingLater(w http.ResponseWriter, r *http.Request, u store.User, until time.Time, done string) {
	ctx := context.WithoutCancel(r.Context())
	_, back := s.localAddress(r.PostFormValue("volver"))
	if back == "" {
		back = "/"
	}
	visible, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err == nil {
		err = s.waitingDesk().Snooze(ctx, actorOf(&u), visible, r.PostFormValue("ref"), until)
	}
	if errors.Is(err, esperapormi.ErrNotWaiting) {
		err = errString(textos.EsperaYaNoEspera.T(ctx))
	}
	s.finish(w, r, back, err, done)
}
