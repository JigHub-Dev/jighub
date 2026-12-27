package web

// Seguir o silenciar una discusión desde su ficha. Pide leer el proyecto y tener cuenta; la oculta, además, moderar.

import (
	"net/http"
	"strconv"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	// Seguir o silenciar es de quien llama y no cambia el proyecto: vale también archivado.
	archivedWrites = append(archivedWrites, "POST /{org}/{proj}/discusiones/{n}/suscripcion")
}

// discussionSubscription: el panel «Avisos». Campo: accion = suscribir | silenciar | quitar.
func (s *Server) discussionSubscription(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	ctx, sub := r.Context(), discussionSubject(ref, d.Number)
	var err error
	msg := textos.IssuesDDiscFlashSigues.T(ctx)
	switch r.PostFormValue("accion") {
	case "silenciar":
		err = s.conv.SetSubscription(ctx, sub, u.ID, conv.SubMuted)
		msg = textos.IssuesDDiscFlashSilenciada.T(ctx)
	case "quitar":
		_, err = s.conv.ClearSubscription(ctx, sub, u.ID)
		msg = textos.IssuesDDiscFlashYaNoSigues.T(ctx)
	default:
		err = s.conv.SetSubscription(ctx, sub, u.ID, conv.SubSubscribed)
	}
	s.finish(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(int(d.Number))+"#avisos", err, msg)
}
