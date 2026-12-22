package migrate

import "sync/atomic"

// JIGHUB_MIGRATE=off cierra «Migrar desde GitHub, GitLab, Gitea o Bitbucket»: la pantalla, el formulario, reanudar y el trabajo de la cola. Lo que
// ya se trajo se sigue viendo y una migración se puede cancelar. Nace encendido, también en la nube. La pieza de código, además, va
// por la importación (JIGHUB_GIT_IMPORT).

// Soon es lo que se dice a quien pide algo apagado.
const Soon = "Migrar desde GitHub, GitLab, Gitea o Bitbucket se abrirá pronto."

// closed es el mismo dato para las páginas, que no ofrecen lo que está apagado.
var closed atomic.Bool

// Offered dice si se ofrece migrar.
func Offered() bool { return !closed.Load() }

// SetOff abre o cierra las migraciones: las del servicio y lo que las páginas ofrecen.
func (s *Service) SetOff(off bool) {
	s.Off = off
	closed.Store(off)
}
