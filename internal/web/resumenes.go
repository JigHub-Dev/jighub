package web

// Resumen de una conversación hecho por el agente de quien lo pide (internal/resumen): fijado arriba en issues, propuestas y
// discusiones. La web lo pide, lo retira y lo borra; escribirlo es cosa del agente, por la API.

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/resumen"
	"jighub/internal/store"
)

// longConversation es desde cuántos comentarios la web ofrece pedir un resumen. Por la API y «jh» se puede pedir siempre.
const longConversation = 8

// SummaryVM es la tarjeta del resumen; nil: no hay nada que enseñar.
type SummaryVM struct {
	Base      string
	Summary   *resumen.Summary
	HTML      string
	Requested bool
	CanAsk    bool
	CanDelete bool
}

func init() {
	for k, v := range map[string][2]string{
		"resumen-pedido":   {"ok", "Pedido. Tu agente lo verá entre sus peticiones de resumen."},
		"resumen-retirado": {"ok", "Petición retirada."},
		"resumen-borrado":  {"ok", "Resumen borrado."},
		"resumen-fallo":    {"peligro", "No pudimos hacerlo. Es un fallo nuestro; inténtalo de nuevo."},
	} {
		flashTexts[k] = v
	}
}

func (s *Server) registerSummaries(p *http.ServeMux) {
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/resumen", s.project(s.writer(authz.ProjectComment, s.summaryAction("issue"))))
	p.HandleFunc("POST /{org}/{proj}/propuestas/{n}/resumen", s.project(s.writer(authz.ProjectComment, s.summaryAction("proposal"))))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/resumen", s.project(s.writer(authz.ProjectComment, s.summaryAction("discussion"))))
}

func (s *Server) summaries() *resumen.Service { return resumen.New(s.q, s.conv) }

func summaryActor(ctx context.Context, u store.User) authz.Actor {
	if a, ok := ctxActor(ctx); ok {
		return a
	}
	return authz.ActorOf(u)
}

// summaryVM arma la tarjeta. Un fallo al leerla no tumba la página de la conversación: se anota y no se enseña.
func (s *Server) summaryVM(ctx context.Context, ref ProjectRef, u *store.User, sub conv.Subject, base string, cv conv.Conversation) *SummaryVM {
	sum, err := s.summaries().Get(ctx, sub)
	if err != nil {
		slog.Warn("no se pudo leer el resumen", "conversación", sub.Kind+" "+sub.Key, "err", err)
		return nil
	}
	vm := &SummaryVM{Base: base, Summary: sum}
	if sum != nil && !sum.Withdrawn {
		vm.HTML = s.conv.RenderMarkdown(ctx, sub.Project, sum.Body)
	}
	if u != nil {
		actor := summaryActor(ctx, *u)
		if vm.Requested, err = s.summaries().Requested(ctx, sub, u.ID); err != nil {
			slog.Warn("no se pudo leer la petición de resumen", "err", err)
		}
		if sum != nil {
			vm.CanDelete = resumen.CanRemove(ctx, s.authz, actor, ref.Project, sum, nil)
		}
		if sum != nil || cv.Count >= longConversation {
			vm.CanAsk = s.summaries().Allowed(ctx, s.authz, actor, ref.Project, sub, nil)
		}
	}
	if sum == nil && !vm.Requested && !vm.CanAsk {
		return nil
	}
	return vm
}

// summaryPage es la conversación de la ruta y la dirección de su página; ya contestó si no la hay.
func (s *Server) summaryPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, kind string) (conv.Subject, string, bool) {
	ctx := r.Context()
	switch kind {
	case "issue":
		i, ok := s.issueOf(w, r, ref)
		if !ok {
			return conv.Subject{}, "", false
		}
		return issueSubject(ref, i.Number), issueBase(ref, i.Number), true
	case "discussion":
		if n, ok := parseNumber(r); ok && ref.Project.DiscussionsOn {
			if d, _, err := s.com.DiscussionByNumber(ctx, ref.Project.ID, n); err == nil && (!d.Hidden || s.canModerate(ctx, &u, ref)) {
				sub := discussionSubject(ref, n)
				return sub, ref.Base() + "/discusiones/" + sub.Key, true
			}
		}
	case "proposal":
		if n, ok := parseNumber(r); ok {
			if pr, err := s.props.Get(ctx, ref.Project, int(n)); err == nil {
				sub := proposals.Subject(convProject(ref), pr.Number)
				return sub, ref.Base() + "/propuestas/" + sub.Key, true
			}
		}
	}
	s.notFound(w, r)
	return conv.Subject{}, "", false
}

func (s *Server) summaryAction(kind string) writeFn {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		ctx := r.Context()
		sub, base, ok := s.summaryPage(w, r, ref, u, kind)
		if !ok {
			return
		}
		if r.FormValue("volver") == "" {
			r.Form.Set("volver", base)
		}
		actor := summaryActor(ctx, u)
		code, err := "", error(nil)
		switch r.FormValue("accion") {
		case "pedir":
			if !s.summaries().Allowed(ctx, s.authz, actor, ref.Project, sub, nil) {
				s.done(w, r, ref, "nopuedes", "")
				return
			}
			code, err = "resumen-pedido", s.summaries().Request(ctx, sub, u.ID)
		case "retirar":
			code = "resumen-retirado"
			_, err = s.summaries().Cancel(ctx, sub, u.ID)
		case "borrar":
			sum, gerr := s.summaries().Get(ctx, sub)
			if gerr != nil || sum == nil {
				code, err = "resumen-borrado", gerr
				break
			}
			if !resumen.CanRemove(ctx, s.authz, actor, ref.Project, sum, nil) {
				s.done(w, r, ref, "nopuedes", "")
				return
			}
			if code, err = "resumen-borrado", s.summaries().Delete(ctx, sub); err == nil {
				s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationSummaryDeleted, ResourceKind: sub.Kind,
					ResourceID: ref.Project.Slug + ":" + sub.Key, IP: clientIP(r)}.By(actor))
			}
		}
		if err != nil {
			s.logErr(r, err)
			code = "resumen-fallo"
		}
		s.done(w, r, ref, code, "resumen")
	}
}
