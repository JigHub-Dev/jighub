package web

// Revisión por lotes de la pestaña Archivos: los comentarios por línea se pueden dejar como pendientes (`pendiente`/`pending` en
// POST cambio/{tx}/comentarios) y se envían o descartan de golpe. Reglas y modelo: docs/CONVERSACION.md, «Revisión por lotes».

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/review"
	"jighub/internal/store"
)

// quietHeader marca una petición cuya escritura es personal (un borrador): `pulseWrite` no manda señal a la página en vivo de
// nadie. La pone el handler sobre la petición ya recibida; si un cliente la manda por su cuenta, lo único que consigue es callar
// las señales de su propia escritura (son solo un aviso de «algo cambió»: nadie pierde datos).
const quietHeader = "X-Jighub-Silencio"

func quiet(r *http.Request) { r.Header.Set(quietHeader, "1") }

// submitBatch envía la revisión: publica de golpe los comentarios pendientes de quien mira y, según `estado`, deja la revisión
// posterior. `estado` es comment (solo comentarios), ok (revisado, sin reparos) o concern (con reparos: `body` obligatorio).
// Cualquiera que pueda comentar envía «comment»; «ok» y «concern» piden poder entrar cambios, como el formulario de revisión.
func (s *Server) submitBatch(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := parseTx(r)
	if !ok || !s.landExists(ctx, ref, tx) {
		s.notFound(w, r)
		return
	}
	var in struct {
		State string `json:"state"`
		Body  string `json:"body"`
	}
	if wantsJSON(r) {
		_ = readInput(r, &in)
	} else {
		in.State, in.Body = r.FormValue("estado"), r.FormValue("body")
	}
	if in.State == "" {
		in.State = review.BatchComment
	}
	if in.State != review.BatchComment && !s.can(ctx, &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	n, err := s.reviews.SubmitBatch(ctx, convProject(ref), ref.Project.JigdProject, tx, convActor(u), in.State, in.Body)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusOK, map[string]any{"sent": n})
		return
	}
	s.done(w, r, ref, "lote-enviado", "conversacion")
}

// discardBatch borra todos los comentarios pendientes de quien mira en este cambio. No avisa a nadie: nadie los había visto.
func (s *Server) discardBatch(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := parseTx(r)
	if !ok || !s.landExists(ctx, ref, tx) {
		s.notFound(w, r)
		return
	}
	quiet(r)
	n, err := s.conv.DiscardPending(ctx, landSubject(ref, tx), u.ID)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusOK, map[string]any{"discarded": n})
		return
	}
	s.done(w, r, ref, "lote-descarte", "")
}
