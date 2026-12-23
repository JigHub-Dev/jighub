package conv

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/antes"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Todo aviso de la conversación sale por `notice`: ahí se miran el bloqueo personal, que un comentario no avise dos veces y los
// topes, para que nadie pueda inundar de avisos a otra persona. Pasar de un tope no falla la escritura: deja de avisar.

// NoticeLimits son los topes de avisos entre quienes no trabajan juntos en el proyecto (o no lo hace una de las dos partes).
// Quienes sí, los enjambres sobre todo, mencionan mucho y tienen los de abajo multiplicados.
type NoticeLimits struct {
	PerComment int // personas avisadas por un comentario
	PerDay     int // avisos a personas que una cuenta (con sus agentes) puede provocar en 24 horas
}

// Factores de quienes trabajan juntos y topes de correo por cuenta que escribe, en 24 horas.
const (
	memberPerComment = 10
	memberPerDay     = 100
	// mailPerPerson es cuántos avisos de una misma cuenta salen por correo a una persona; mailStrangers, a cuántas personas ajenas
	// en total: así una sola cuenta no se queda con el cupo de correo del día.
	mailPerPerson       = 3
	mailPerPersonMember = 30
	mailStrangers       = 10
	noticeWindow        = 24 * time.Hour
)

// verdict es lo que se hace con un aviso de una cuenta a una persona.
type verdict struct {
	send     bool
	mail     bool
	stranger bool // no trabajan juntos: el correo no lleva el texto
}

// allow cuenta, dentro de la transacción de q, un aviso de la cuenta by a la persona to y dice si sale y si sale por correo.
func (s *Service) allow(ctx context.Context, q *store.Queries, by, to, project uuid.UUID, commentSoFar int) (verdict, error) {
	ok := verdict{send: true, mail: true}
	if s.Limits == nil || by == to {
		return ok, nil
	}
	u, err := q.GetUser(ctx, by)
	if errors.Is(err, pgx.ErrNoRows) {
		return ok, nil
	} else if err != nil {
		return verdict{}, err
	}
	account := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		account = *u.ResponsibleUserID
	}
	together := s.Member != nil && s.Member(ctx, by, project) && s.Member(ctx, to, project)
	if err := q.LockTextLimit(ctx, account); err != nil {
		return verdict{}, err
	}
	now := time.Now()
	since := pgtype.Timestamptz{Time: now.Add(-noticeWindow), Valid: true}
	if err := q.PruneNoticeSends(ctx, store.PruneNoticeSendsParams{Account: account, Before: since}); err != nil {
		return verdict{}, err
	}
	n, err := q.CountNoticeSends(ctx, store.CountNoticeSendsParams{Recipient: to, Account: account, Since: since})
	if err != nil {
		return verdict{}, err
	}
	v := verdict{stranger: !together}
	perComment, perDay, used, perPerson := s.Limits.PerComment, s.Limits.PerDay, n.Strangers, int64(mailPerPerson)
	if together {
		perComment, perDay, used, perPerson = perComment*memberPerComment, perDay*memberPerDay, n.Total, mailPerPersonMember
	}
	if perComment > 0 && commentSoFar >= perComment || perDay > 0 && used >= int64(perDay) {
		return v, nil
	}
	v.send = true
	v.mail = n.MailedTo < perPerson && (together || n.StrangersMailed < mailStrangers)
	return v, q.AddNoticeSend(ctx, store.AddNoticeSendParams{Account: account, Recipient: to, Stranger: v.stranger, Mailed: v.mail,
		CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}})
}

// Allowance es `allow` para un aviso que no es de la conversación (comentarios de una propuesta): dice si puede salir por correo
// y si puede llevar el texto. Lo que se ve en la web no cambia.
func (s *Service) Allowance(ctx context.Context, by, to, project uuid.UUID) (mail, text bool, err error) {
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		v, err := s.allow(ctx, q, by, to, project, 0)
		mail, text = v.send && v.mail, !v.stranger
		return err
	})
	return mail, text, err
}

// outgoing es un aviso de la conversación antes de filtrarlo.
type outgoing struct {
	store.InsertNoticeParams
	request *uuid.UUID // solicitud de revisión
}

// notice guarda el aviso si le puede llegar a su destinatario y dice si lo guardó.
func (s *Service) notice(ctx context.Context, q *store.Queries, actor Actor, n outgoing) (bool, error) {
	// Eliminar para siempre un texto ajeno es moderación (segunda.go): ni el bloqueo ni los topes la callan.
	if n.Kind == NoticePurgeRequest || n.Kind == NoticePurgeConfirm {
		return true, q.InsertNotice(ctx, n.InsertNoticeParams)
	}
	// La cuenta que hay detrás de quien lo recibe; un agente solo conocido por su nombre no tiene.
	var to []store.User
	if n.RecipientUserID != nil {
		u, err := q.GetUser(ctx, *n.RecipientUserID)
		if err != nil {
			return false, err
		}
		to = []store.User{u}
	} else if n.RecipientAgent != nil {
		us, err := antes.Users(ctx, q, []string{*n.RecipientAgent}) // el nombre de jig puede ser el de antes de la cuenta
		if err != nil {
			return false, err
		}
		for _, u := range us {
			to = append(to, u)
		}
	}
	if actor.UserID != nil {
		silenced, err := notify.Silenced(ctx, q, *actor.UserID, to)
		if err != nil {
			return false, err
		}
		if len(to) > 0 && silenced[to[0].ID] {
			return false, nil
		}
	}
	if all, err := s.silencedAll(ctx, q, n.InsertNoticeParams); err != nil || all {
		return false, err
	}
	soFar := 0
	if n.CommentID != nil {
		sent, err := q.CommentNoticeRecipients(ctx, *n.CommentID)
		if err != nil {
			return false, err
		}
		for _, r := range sent {
			if same(r.RecipientUserID, n.RecipientUserID) && same(r.RecipientAgent, n.RecipientAgent) {
				return false, nil
			}
		}
		soFar = len(sent)
	} else if n.request == nil {
		// Cerrar y reabrir, o quitar y volver a asignar, no apila avisos iguales sin leer.
		unread, err := q.HasUnreadNotice(ctx, store.HasUnreadNoticeParams{ProjectID: n.ProjectID, SubjectKind: n.SubjectKind,
			SubjectKey: n.SubjectKey, Kind: n.Kind, FromName: n.FromName, RecipientUserID: n.RecipientUserID, RecipientAgent: n.RecipientAgent})
		if err != nil || unread && n.Kind != "review" && n.Kind != "review_ok" {
			return false, err
		}
	}
	if actor.UserID != nil && len(to) > 0 {
		v, err := s.allow(ctx, q, *actor.UserID, to[0].ID, n.ProjectID, soFar)
		if err != nil || !v.send {
			return false, err
		}
		n.Quiet, n.Stranger = !v.mail, v.stranger
	}
	if n.request != nil {
		return true, q.InsertReviewRequestNotice(ctx, store.InsertReviewRequestNoticeParams{
			RecipientUserID: n.RecipientUserID, RecipientAgent: n.RecipientAgent, ProjectID: n.ProjectID, SubjectKey: n.SubjectKey,
			FromName: n.FromName, Excerpt: n.Excerpt, RequestID: n.request, Quiet: n.Quiet, Stranger: n.Stranger,
		})
	}
	return true, q.InsertNotice(ctx, n.InsertNoticeParams)
}

func same[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
