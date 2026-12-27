// Package primeras publica lo aprobado de la cola de primera contribución (conv/retencion.go). Lo usan la web y la API, para
// que aprobar haga lo mismo que habría hecho escribirlo sin cola: firmarlo su autor, avisar y marcar la actividad.
package primeras

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Queue es lo que hace falta para publicar.
type Queue struct {
	Conv   *conv.Service
	Issues *issues.Service
	Props  *proposals.Service // nil: sin avisos propios de propuestas
	Com    *community.Service // nil: no se publican discusiones
	Q      store.Querier
}

// Path es la ruta, bajo la base del proyecto, del objeto del que cuelga un comentario en espera («/issues/7»).
func (x Queue) Path(h conv.Held) string {
	if k, ok := x.Conv.KindOf(h.SubjectKind); ok && h.Kind == conv.HeldKindComment && k.Path != nil {
		return k.Path(h.SubjectKey)
	}
	return ""
}

// Where es cómo se nombra lo retenido, en el idioma de ctx: «issue nuevo», «discusión nueva en ideas», o la referencia de lo
// que comenta («#7», «@13»).
func (x Queue) Where(ctx context.Context, h conv.Held) string {
	switch {
	case h.Kind == conv.HeldKindIssue:
		return textos.ComunidadPortalEsperaDeIssue.T(ctx)
	case h.Kind == conv.HeldKindProposal:
		return textos.ComunidadPortalEsperaDePropuesta.T(ctx)
	case h.Kind == conv.HeldKindDiscussion && h.Extra.Discussion != nil:
		return textos.ComunidadPortalEsperaDeDiscusionEn.T(ctx, h.Extra.Discussion.Category)
	case h.Kind == conv.HeldKindDiscussion: // aprobada: la fila ya no guarda la categoría
		return textos.ComunidadPortalEsperaDeDiscusion.T(ctx)
	}
	ref := h.SubjectKey
	if k, ok := x.Conv.KindOf(h.SubjectKind); ok && k.Ref != nil {
		ref = k.Ref(h.SubjectKey)
	}
	if h.SubjectKind == "discussion" {
		return textos.ComunidadPortalEsperaComentaHilo.T(ctx, h.SubjectKey)
	}
	return textos.ComunidadPortalEsperaComentaEn.T(ctx, ref)
}

// Approve publica el texto id de la cola de p y devuelve la ruta, bajo la base del proyecto, de lo creado. by ya se comprobó
// que es una persona que mantiene el proyecto.
func (x Queue) Approve(ctx context.Context, p store.Project, orgSlug string, id, by uuid.UUID) (string, error) {
	h, err := x.Conv.HeldGet(ctx, p.ID, id)
	if err != nil {
		return "", err
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: orgSlug, Slug: p.Slug}
	if h.Kind == conv.HeldKindIssue {
		i, err := x.Issues.ApproveHeld(ctx, cp, h, by)
		if err != nil {
			return "", err
		}
		x.Conv.HeldNotice(ctx, p.ID, false)
		return "/issues/" + strconv.Itoa(i.Number), nil
	}
	if h.Kind == conv.HeldKindProposal {
		if x.Props == nil {
			return "", conv.ErrHeldDecided
		}
		pr, err := x.Props.ApproveHeld(ctx, p, h, by)
		if err != nil {
			return "", err
		}
		x.Conv.HeldNotice(ctx, p.ID, false)
		return "/propuestas/" + strconv.Itoa(pr.Number), nil
	}
	if h.Kind == conv.HeldKindDiscussion {
		n, err := x.approveDiscussion(ctx, p, cp, h, by)
		if err != nil {
			return "", err
		}
		x.Conv.HeldNotice(ctx, p.ID, false)
		return "/discusiones/" + n, nil
	}
	sub := conv.Subject{Project: cp, Kind: h.SubjectKind, Key: h.SubjectKey}
	c, err := x.Conv.ApproveHeld(ctx, sub, h, by)
	if err != nil {
		return "", err
	}
	x.Conv.HeldNotice(ctx, p.ID, false)
	// Lo que la web y la API hacen después de guardar un comentario. Ya está publicado: un fallo aquí no lo deshace.
	n, _ := strconv.Atoi(h.SubjectKey)
	switch h.SubjectKind {
	case "issue":
		_ = x.Issues.Touch(ctx, cp, n)
	case "discussion":
		_ = x.Q.TouchDiscussion(ctx, store.TouchDiscussionParams{ProjectID: p.ID, Number: int32(n)})
	case "proposal":
		if x.Props != nil {
			pr, err := x.Props.Get(ctx, p, n)
			author, uerr := x.Q.GetUser(ctx, h.AuthorID)
			if err == nil && uerr == nil {
				x.Props.NotifyComment(ctx, p, pr, author, c)
			}
		}
	}
	return x.Path(h) + "#c-" + c.ID.String(), nil
}

// approveDiscussion abre la discusión que esperaba, firmada por su autor, con su texto en la misma transacción que la crea y
// cierra la fila de la cola; ahora toma número, avisa y dispara lo que dispare. Devuelve su número.
func (x Queue) approveDiscussion(ctx context.Context, p store.Project, cp conv.Project, h conv.Held, by uuid.UUID) (string, error) {
	if x.Com == nil || h.Extra.Discussion == nil || h.ProjectID != p.ID || h.State == conv.HeldApproved {
		return "", conv.ErrHeldDecided
	}
	author, err := x.Q.GetUser(ctx, h.AuthorID)
	if err != nil {
		return "", err
	}
	opening, err := conv.ReadOpening(ctx, h.Body)
	if err != nil {
		return "", err
	}
	actor := h.Actor()
	sub := conv.Subject{Project: cp, Kind: "discussion"}
	_, err = x.Com.OpenDiscussion(conv.Releasing(ctx, p.ID, h.ID, by), community.NewDiscussion{
		Project: p, Author: author, Category: h.Extra.Discussion.Category, Title: h.Title, PollOptions: h.Extra.Discussion.Options,
		PollCloses:   h.Extra.Discussion.Closes,
		PollMultiple: h.Extra.Discussion.Multiple,
		BodyBytes:    len(h.Body),
		InTx: func(ctx context.Context, q *store.Queries, d store.Discussion) error {
			sub.Key = strconv.Itoa(int(d.Number))
			if err := x.Conv.OpenIn(ctx, q, sub, actor, opening); err != nil {
				return err
			}
			return x.Conv.MarkReleased(ctx, sub.Key)
		},
	})
	if err != nil {
		return "", err
	}
	x.Conv.Announce(ctx, sub, actor, conv.OccurredDiscussionOpened)
	return sub.Key, nil
}
