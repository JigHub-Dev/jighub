package web

// El comentario fijado arriba de una conversación (internal/fijados): lo fija quien puede entrar cambios.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/fijados"
	"jighub/internal/store"
)

// PinVM es la tarjeta del comentario fijado.
type PinVM struct {
	Pin  fijados.Pin
	HTML string
	Base string
}

func init() {
	for k, v := range map[string][2]string{
		"fijado":         {"ok", "Comentario fijado."},
		"fijado-quitado": {"ok", "Ya no está fijado."},
		"fijado-no":      {"aviso", "Ese comentario no se puede fijar: está borrado u oculto."},
	} {
		flashTexts[k] = v
	}
}

func (s *Server) registerPins(p *http.ServeMux) {
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/fijado", s.project(s.writer(authz.ProjectLand, s.pinAction("issue"))))
	p.HandleFunc("POST /{org}/{proj}/propuestas/{n}/fijado", s.project(s.writer(authz.ProjectLand, s.pinAction("proposal"))))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/fijado", s.project(s.writer(authz.ProjectLand, s.pinAction("discussion"))))
}

// pinned pone en vm la tarjeta del fijado y si quien mira puede fijar.
func (s *Server) pinned(ctx context.Context, ref ProjectRef, u *store.User, sub conv.Subject, vm *ChangeVM, base string) {
	vm.CanPin = u != nil && s.can(ctx, u, authz.ProjectLand, ref)
	pin, err := fijados.New(s.q).Get(ctx, sub)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer el comentario fijado", "error", err)
		return
	}
	if pin != nil {
		vm.Pinned = &PinVM{Pin: *pin, HTML: s.conv.RenderMarkdown(ctx, sub.Project, pin.Body), Base: base}
	}
}

func (s *Server) pinAction(kind string) writeFn {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		ctx := r.Context()
		sub, base, ok := s.summaryPage(w, r, ref, u, kind)
		if !ok {
			return
		}
		if r.FormValue("volver") == "" {
			r.Form.Set("volver", base)
		}
		code, action := "fijado", audit.CommentPinned
		var err error
		if r.FormValue("accion") == "quitar" {
			code, action = "fijado-quitado", audit.CommentUnpinned
			err = fijados.New(s.q).Remove(ctx, sub)
		} else if id, perr := uuid.Parse(r.FormValue("comentario")); perr != nil {
			err = fijados.ErrComment
		} else {
			err = fijados.New(s.q).Set(ctx, sub, id, u.ID)
		}
		if err != nil {
			s.logErr(r, err)
			code = "fijado-no"
		} else {
			s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: sub.Kind,
				ResourceID: ref.Project.Slug + ":" + sub.Key, IP: clientIP(r)}.By(summaryActor(ctx, u)))
		}
		s.done(w, r, ref, code, "")
	}
}
