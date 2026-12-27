package proposals

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Avisos de propuestas (docs/PROPUESTAS-TRONCOS-VERSIONES.md, «Avisos»). Todos son `notify.KindProposal`: llevan `Subject`
// «propuesta #N», `Data.number` (para la vista previa de «Avisos») y un `Href` completo, con organización y proyecto.

// Href es el enlace de una propuesta: /{org}/{proyecto}/propuestas/N.
func (s *Service) Href(ctx context.Context, p store.Project, number int) string {
	org := s.cp(ctx, p).OrgSlug
	return fmt.Sprintf("/%s/%s/propuestas/%d", url.PathEscape(org), url.PathEscape(p.Slug), number)
}

func subjectOf(number int32) string { return fmt.Sprintf("propuesta #%d", number) } // idioma: no (clave del asunto)

// Resumen de lo que cambia una propuesta, para el cuerpo del aviso: «3 archivos, +12 −4».
func summary(ctx context.Context, files, added, removed int) string {
	return fmt.Sprintf("%s, +%d −%d", textos.RevisionAvisoResumen.T(ctx, files), added, removed)
}

// wordings es un aviso que va a varias personas, dicho en cada idioma: a cada una le llega el suyo (notify.Event.Wordings).
func wordings(ctx context.Context, say func(context.Context) notify.Wording) map[idioma.Lengua]notify.Wording {
	out := map[idioma.Lengua]notify.Wording{}
	for _, l := range []idioma.Lengua{idioma.EN, idioma.ES} {
		out[l] = say(idioma.Con(ctx, string(l)))
	}
	return out
}

func (s *Service) notifyOpened(ctx context.Context, p store.Project, row store.Proposal, changes []Change) {
	if s.OnOpened != nil {
		s.OnOpened(ctx, p, int(row.Number))
	}
	if s.hub == nil {
		return
	}
	var added, removed int
	for _, c := range changes {
		added += c.Added
		removed += c.Removed
	}
	say := wordings(ctx, func(ctx context.Context) notify.Wording {
		return notify.Wording{Title: textos.RevisionAvisoPropone.T(ctx, row.AuthorName, row.Title), Body: summary(ctx, len(changes), added, removed)}
	})
	s.publish(ctx, row.AuthorID, notify.Event{
		Project: p, Kind: notify.KindProposal, Actor: row.AuthorName, Subject: subjectOf(row.Number),
		Title: say[idioma.ES].Title, Body: say[idioma.ES].Body, Wordings: say,
		Href: s.Href(ctx, p, int(row.Number)), Key: fmt.Sprintf("propuesta:%s:%d:abierta", p.ID, row.Number),
		Data:   map[string]any{"number": row.Number, "te_espera": true}, // va al teléfono (internal/push)
		Except: s.muters(ctx, p, int(row.Number)),
	})
}

// publish publica el aviso de algo que hizo la cuenta by (nil: nadie con cuenta): a quien la bloqueó no le llega.
func (s *Service) publish(ctx context.Context, by *uuid.UUID, ev notify.Event) {
	var err error
	if by == nil {
		_, err = s.hub.Publish(ctx, ev)
	} else {
		_, err = s.hub.PublishFrom(ctx, *by, ev)
	}
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se publicó el aviso", "proyecto", ev.Project.ID, "clave", ev.Key, "error", err)
	}
}

// recipientOf es a quien se le avisa de lo que le pasa a la propuesta: su responsable si la subió un agente; si no, la autora.
func recipientOf(row store.Proposal) (uuid.UUID, bool) {
	if row.ResponsibleID != nil {
		return *row.ResponsibleID, true
	}
	if row.AuthorID != nil {
		return *row.AuthorID, true
	}
	return uuid.UUID{}, false
}

func (s *Service) notifyAuthor(ctx context.Context, p store.Project, row store.Proposal, by *uuid.UUID, who, what, kind string) []uuid.UUID {
	return s.notifyAuthorIn(ctx, p, row, by, who, func(context.Context) string { return what }, kind)
}

// notifyAuthorIn es notifyAuthor con lo que pasó dicho en el idioma de quien lo recibe.
func (s *Service) notifyAuthorIn(ctx context.Context, p store.Project, row store.Proposal, by *uuid.UUID, who string, what func(context.Context) string, kind string) []uuid.UUID {
	if s.hub == nil {
		return nil
	}
	t, ok := recipientOf(row)
	if !ok || s.muted(ctx, p, int(row.Number), t) {
		return nil
	}
	s.publish(ctx, by, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: who, Subject: subjectOf(row.Number),
		Title: fmt.Sprintf("%s %s: #%d %s", who, what(s.languageOf(ctx, t)), row.Number, row.Title), Href: s.Href(ctx, p, int(row.Number)),
		Key:  fmt.Sprintf("propuesta:%s:%d:%s", p.ID, row.Number, kind),
		Data: map[string]any{"number": row.Number}, Mail: mailCategory(kind),
	})
	return []uuid.UUID{t}
}

// mailCategory es la categoría de correo de lo que se le cuenta a la autora: unida es una unión; cerrada, una revisión.
func mailCategory(kind string) string {
	if kind == "merged" {
		return notify.CatMerge
	}
	return notify.CatReview
}

// NotifyComment avisa de un comentario nuevo en una propuesta: a la autora o a quienes aprueban (noticeComment) y, a quienes la
// siguen y no recibieron ya ese aviso, una mención o una respuesta, en «Avisos».
func (s *Service) NotifyComment(ctx context.Context, p store.Project, pr Proposal, by store.User, c store.ConvComment) {
	if c.PendingBy != nil {
		return // lo pendiente de una revisión por lotes no avisa hasta publicarse
	}
	told := s.noticeComment(ctx, p, pr, by, c)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTimeout)
	defer cancel()
	if err := s.conv.NotifyFollowers(ctx, Subject(s.cp(ctx, p), pr.Number), convActor(by), conv.FollowNotice{Kind: conv.NoticeFollowComment, CommentID: &c.ID, Excerpt: c.Body, Except: told}); err != nil {
		slog.Warn("propuestas: no se pudo avisar a quienes la siguen", "propuesta", pr.Number, "error", err)
	}
}

// noticeComment (COMUNIDAD §8, por excepción): si lo escribe alguien que no es la
// autora, le llega a la autora (o a su responsable, si es un agente); si lo escribe la autora, a quienes aprueban. Nunca a
// quien comenta ni a quien la silenció, y solo mientras la propuesta siga abierta. Varios comentarios seguidos suman a un mismo
// aviso abierto. A quien ese comentario ya le llegó como respuesta o mención no le llega otra vez. Devuelve quiénes quedan
// avisados.
func (s *Service) noticeComment(ctx context.Context, p store.Project, pr Proposal, by store.User, c store.ConvComment) []uuid.UUID {
	if s.hub == nil || pr.State != StateOpen {
		return nil
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(pr.Number)})
	if err != nil {
		return nil
	}
	t, hasTarget := recipientOf(row)
	byAuthor := row.AuthorID != nil && *row.AuthorID == by.ID || row.ResponsibleID != nil && *row.ResponsibleID == by.ID
	if !byAuthor { // quien contesta ya no la tiene pendiente
		s.closeAsk(ctx, p, int32(pr.Number), by.ID)
	}
	ev := notify.Event{
		Project: p, Kind: notify.KindProposal, Actor: by.Handle, Subject: subjectOf(row.Number), Body: excerpt(c.Body, 200),
		Href: s.Href(ctx, p, int(row.Number)) + "#c-" + c.ID.String(), Key: fmt.Sprintf("propuesta:%s:%d:comentario:%s", p.ID, row.Number, c.ID),
		Data: map[string]any{"number": row.Number}, Except: []uuid.UUID{by.ID}, Coalesce: true,
	}
	var told []uuid.UUID
	noticed := s.noticedBy(ctx, c.ID)
	ev.Except = append(ev.Except, noticed...)
	if byAuthor {
		if pr.Draft {
			return nil // un borrador no avisa a quienes aprueban hasta que se marque lista
		}
		ev.Wordings = wordings(ctx, func(ctx context.Context) notify.Wording { // sin Targets: quienes aprueban
			return notify.Wording{Title: textos.RevisionAvisoRespondio.T(ctx, by.Handle, row.Number, row.Title)}
		})
		ev.Title = ev.Wordings[idioma.ES].Title
		ev.Data["te_espera"] = true
		ev.Except = append(ev.Except, s.muters(ctx, p, pr.Number)...)
		if told, err = s.hub.Approvers(ctx, p); err != nil {
			slog.Warn("propuestas: no se pudo saber quién aprueba", "propuesta", pr.Number, "error", err)
		}
	} else {
		if !hasTarget || s.muted(ctx, p, pr.Number, t) {
			return nil
		}
		ev.Targets, ev.Mail = []uuid.UUID{t}, notify.CatReply
		told = ev.Targets
		ev.Title = textos.RevisionAgentesAvisoComento.T(s.languageOf(ctx, t), by.Handle, int(row.Number), row.Title)
		mail, text, err := s.conv.Allowance(ctx, by.ID, t, p.ID)
		if err != nil {
			return nil
		}
		if !mail {
			ev.Mail = "" // queda en la web; por correo, solo a quien pidió los avisos inmediatos de sus proyectos
		}
		if !text {
			ev.Body = ""
		}
	}
	s.publish(ctx, &by.ID, ev)
	return append(told, noticed...)
}

// noticedBy son las cuentas a las que la conversación ya avisó de ese comentario (una respuesta en su hilo, una mención).
func (s *Service) noticedBy(ctx context.Context, comment uuid.UUID) []uuid.UUID {
	rows, err := s.q.CommentNoticeRecipients(ctx, comment)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo saber a quién avisó ya la conversación", "comentario", comment, "error", err)
		return nil // mejor repetido que perdido
	}
	var out []uuid.UUID
	for _, r := range rows {
		if r.RecipientUserID != nil {
			out = append(out, *r.RecipientUserID)
		}
	}
	return out
}

func excerpt(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
