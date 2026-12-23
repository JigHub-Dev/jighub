package web

// Bloquear y desbloquear un entorno (deployments/bloqueo.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) envLock(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name := r.PathValue("name")
	_, err := s.deploys.Lock(r.Context(), ref.Project, s.depWho(r, &u), name, r.FormValue("motivo"))
	s.depDone(w, r, envBack(r, ref), err, name+" bloqueado: solo entra la vuelta atrás.")
}

func (s *Server) envUnlock(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name := r.PathValue("name")
	_, err := s.deploys.Unlock(r.Context(), ref.Project, s.depWho(r, &u), name)
	s.depDone(w, r, envBack(r, ref), err, name+" desbloqueado.")
}
