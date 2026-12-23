package conv

// Menciones de equipo, `@org/equipo` (docs/diseno/MENCIONAR-EQUIPOS.md): avisan a las personas del equipo que pueden leer
// el texto. Cada aviso pasa por `notice`, así que el bloqueo, los topes y el «una vez por comentario» valen igual.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/antes"
	"jighub/internal/md"
	"jighub/internal/store"
)

const (
	// maxTeamsPerText son los equipos a los que avisa un texto; los demás se quedan como texto.
	maxTeamsPerText = 3
	// maxTeamNotices: un comentario no lleva a más personas que estas por nombrar equipos, ni editándolo.
	maxTeamNotices = 50
	// maxTeamMentionsPerHour son las menciones de equipo con efecto que una cuenta (con sus agentes) puede hacer en una hora.
	maxTeamMentionsPerHour = 10
)

// mentionTeams avisa a los equipos que el texto nombra y no nombraba antes. Solo equipos de la organización del proyecto, y
// solo si quien escribe es de esa organización, que es quien los ve: en un proyecto público, alguien de fuera no convoca a un
// equipo entero. Nada de lo que no sale se le dice a quien escribe: así no averigua qué equipos existen.
func (s *Service) mentionTeams(ctx context.Context, q *store.Queries, sub Subject, c store.ConvComment, actor Actor, body string, toks []md.Token, prev map[string]bool) error {
	var named []md.Token
	for _, t := range toks {
		if t.Kind == md.TokMention && !t.Quoted && t.Team != "" && !prev[t.Key()] {
			named = append(named, t)
		}
	}
	if len(named) == 0 || actor.UserID == nil || sub.Project.OrgID == uuidNil {
		return nil
	}
	org, err := q.OrgByID(ctx, sub.Project.OrgID)
	if err != nil {
		return err
	}
	account, member, err := teamWriter(ctx, q, org.ID, *actor.UserID)
	if err != nil || !member {
		return err
	}
	// Un texto oculto, o en una discusión oculta, solo lo ve quien modera: no se convoca a un equipo a leerlo.
	if hidden, err := isHidden(ctx, q, c); err != nil || hidden {
		return err
	}
	if err := q.LockTextLimit(ctx, account); err != nil {
		return err
	}
	now := time.Now()
	since := pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}
	if err := q.PruneTeamMentions(ctx, store.PruneTeamMentionsParams{Account: account, Before: since}); err != nil {
		return err
	}
	used, err := q.CountTeamMentions(ctx, store.CountTeamMentionsParams{Account: account, Since: since})
	if err != nil {
		return err
	}
	// Lo que el comentario ya avisó cuenta: quitar y volver a poner un equipo no llega a las cincuenta siguientes.
	reached, err := q.CommentNoticeRecipients(ctx, c.ID)
	if err != nil {
		return err
	}
	room, asked := maxTeamNotices-len(reached), 0
	mine, err := antes.OrgSlugs(ctx, q, org.ID, org.Slug) // `@nombre-de-antes/equipo` sigue avisando
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, t := range named {
		if !slices.Contains(mine, t.Name) || done[t.Team] || asked == maxTeamsPerText || room <= 0 || used >= maxTeamMentionsPerHour {
			continue
		}
		done[t.Team] = true
		asked++
		team, err := q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: org.ID, Slug: t.Team})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		members, err := q.ListTeamReachMembers(ctx, team.ID) // nombrar un equipo avisa también a sus subequipos
		if err != nil {
			return err
		}
		before := room
		for _, m := range members {
			if room <= 0 {
				break
			}
			// A los agentes no: cada mención les despierta, y se les nombra uno a uno.
			if m.Kind == "agent" || m.ID == *actor.UserID || !s.reads(ctx, m.ID, sub.Project.ID) {
				continue
			}
			// Quien silenció la conversación solo recibe lo que le nombra a él.
			if muted, err := s.isMuted(ctx, q, sub, m.ID); err != nil {
				return err
			} else if muted {
				continue
			}
			id := m.ID
			sent, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
				RecipientUserID: &id, ProjectID: sub.Project.ID, Kind: "mention", SubjectKind: sub.Kind, SubjectKey: sub.Key,
				CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
			}})
			if err != nil {
				return err
			}
			if !sent {
				continue
			}
			room--
			if err := s.autoSubscribe(ctx, q, sub, id, ReasonMention); err != nil {
				return err
			}
		}
		if room < before {
			used++
			if err := q.AddTeamMention(ctx, store.AddTeamMentionParams{Account: account, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// teamOrg son los nombres, de ahora y de antes, de la organización del proyecto si el texto lleva algo con forma de
// `@org/equipo`; si no, ninguno y sin consultar nada. No sirve sub.Project.OrgSlug: al editar, el sujeto se rehace sin él.
func teamOrg(ctx context.Context, q *store.Queries, sub Subject, toks []md.Token) ([]string, error) {
	if sub.Project.OrgID == uuidNil || !slices.ContainsFunc(toks, func(t md.Token) bool { return t.Team != "" }) {
		return nil, nil
	}
	org, err := q.OrgByID(ctx, sub.Project.OrgID)
	if err != nil {
		return nil, err
	}
	return antes.OrgSlugs(ctx, q, org.ID, org.Slug)
}

// teamWriter dice si quien escribe es de la organización (él o, si es un agente, quien responde por él) y a qué cuenta se le
// cuentan sus menciones de equipo: la de la persona.
func teamWriter(ctx context.Context, q *store.Queries, org, user uuid.UUID) (account uuid.UUID, member bool, err error) {
	ids := []uuid.UUID{user}
	u, err := q.GetUser(ctx, user)
	if err != nil {
		return user, false, err
	}
	account = user
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		account = *u.ResponsibleUserID
		ids = append(ids, account)
	}
	for _, id := range ids {
		_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: id})
		if err == nil {
			return account, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return account, false, err
		}
	}
	return account, false, nil
}
