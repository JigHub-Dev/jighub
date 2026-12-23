package web

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Contestar la pregunta de un agente sin salir de «Para mirar»: la vista previa del aviso trae el mismo formulario que la
// página «Preguntas», y se envía a la ruta del proyecto (questionAnswer), con sus permisos: solo una persona con sesión.

// InboxQuestion es la pregunta que espera tras el aviso elegido.
type InboxQuestion struct {
	QuestionRow
	Base string // /org/proyecto
	Back string // la lista de «Para mirar» a la que se vuelve, con sus filtros
}

// inboxQuestion es la pregunta del aviso it, o nil si no es una, ya no admite respuesta ni corrección o quien mira no es
// miembro.
func (s *Server) inboxQuestion(ctx context.Context, u store.User, it *InboxItem, back string) *InboxQuestion {
	if it.Kind != string(notify.KindQuestion) || it.ProjHref == "" {
		return nil
	}
	_, frag, _ := strings.Cut(it.Href, "#p-") // el aviso lleva a la pregunta en la página del proyecto (issues.noticeQuestion)
	id, err := uuid.Parse(frag)
	if err != nil {
		return nil
	}
	p, err := s.projectAt(ctx, it.ProjHref)
	if err != nil || !s.isMember(ctx, p, &u) {
		return nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil
	}
	ref := ProjectRef{Org: org, Project: p}
	q, err := s.issues.Question(ctx, convProject(ref), id)
	if err != nil || q.State != issues.QuestionWaiting && !q.Correctable() {
		return nil
	}
	a := s.answerer(ctx, ref, &u, q.Owner, s.can(ctx, &u, authz.ProjectLand, ref))
	return &InboxQuestion{Base: ref.Base(), Back: back, QuestionRow: QuestionRow{Question: q, CanAnswer: a.CanAnswer(q)}}
}

// inboxReturn rearma la dirección de «Para mirar» desde el «volver» de un formulario: solo sus filtros, nunca otro sitio.
func inboxReturn(volver string) (string, bool) {
	u, err := url.Parse(volver)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path != "/para-mirar" {
		return "", false
	}
	tipo := u.Query().Get("tipo")
	if !validInboxTipo(tipo) {
		tipo = ""
	}
	return inboxQuery(tipo, u.Query().Get("proyecto"), ""), true
}
