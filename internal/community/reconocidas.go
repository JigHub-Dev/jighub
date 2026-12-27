package community

// Ayuda que no deja commits: responder, revisar, documentar, probar, traducir y diseñar. Quien mantiene la anota en una persona o
// un agente; quien la recibe puede quitarse, y entonces no se la vuelve a anotar en ese proyecto hasta que ella quiera. No hay
// cifras, puntos ni texto libre. Quién puede leer el proyecto o cambiar sus ajustes lo comprueba quien llama (web y API) con
// authz; aquí van los bloqueos, el tope y quién es «ella misma». Nada se cachea.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Las clases de ayuda que se anotan a mano.
const (
	CreditAnswering   = "responder"
	CreditReviewing   = "revisar"
	CreditDocumenting = "documentar"
	CreditTesting     = "probar"
	CreditTranslating = "traducir"
	CreditDesigning   = "disenar"
)

const (
	// MaxCredits son las ayudas anotadas de un proyecto como mucho.
	MaxCredits = 2000
	// creditPrefix marca en contributorsSQL las clases anotadas a mano.
	creditPrefix = "mano:"
)

// CreditKinds son las clases, en el orden en que se enseñan.
var CreditKinds = []string{CreditAnswering, CreditReviewing, CreditDocumenting, CreditTesting, CreditTranslating, CreditDesigning}

var (
	// ErrNoCreditAccount: no hay una cuenta con ese nombre que quien pide pueda ver.
	ErrNoCreditAccount = userError{textos.ComunidadDominioSinCuentaNombre}
	// ErrNoCredit: no hay nada anotado sobre lo que actuar.
	ErrNoCredit = userError{textos.ComunidadDominioSinAnotacion}
	// ErrCreditNotYours: quitar lo de otra persona es de quien mantiene; volver a ponerse, solo de la propia cuenta.
	ErrCreditNotYours = userError{textos.ComunidadDominioSoloCuentaOMantenedor}
	// ErrCreditDeclined: la cuenta se quitó.
	ErrCreditDeclined = userError{textos.ComunidadDominioCuentaSeQuito}
)

var creditNames = map[string]idioma.Texto{
	CreditAnswering: textos.ComunidadDominioAyudaResponder, CreditReviewing: textos.ComunidadDominioAyudaRevisar,
	CreditDocumenting: textos.ComunidadDominioAyudaDocumentar, CreditTesting: textos.ComunidadDominioAyudaProbar,
	CreditTranslating: textos.ComunidadDominioAyudaTraducir, CreditDesigning: textos.ComunidadDominioAyudaDisenar,
}

// CreditName es la clase dicha a una persona.
func CreditName(kind string) string { return CreditNameIn(enEspanol, kind) }

// CreditNameIn es CreditName en el idioma de ctx.
func CreditNameIn(ctx context.Context, kind string) string {
	if t, ok := creditNames[kind]; ok {
		return t.T(ctx)
	}
	return kind
}

// CreditNames junta las clases con comas.
func CreditNames(kinds []string) string { return CreditNamesIn(enEspanol, kinds) }

// CreditNamesIn es CreditNames en el idioma de ctx.
func CreditNamesIn(ctx context.Context, kinds []string) string {
	out := make([]string, len(kinds))
	for i, k := range kinds {
		out[i] = CreditNameIn(ctx, k)
	}
	return strings.Join(out, ", ")
}

// CreditKind lee una clase escrita por una persona.
func CreditKind(raw string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "diseñar" { // idioma: no
		k = CreditDesigning
	}
	return k, slices.Contains(CreditKinds, k)
}

// orderedCredits deja las clases en el orden de CreditKinds.
func orderedCredits(kinds []string) []string {
	out := []string{}
	for _, k := range CreditKinds {
		if slices.Contains(kinds, k) {
			out = append(out, k)
		}
	}
	return out
}

// OwnCredit dice si lo anotado a who es cosa de actor: es la propia cuenta o un agente del que responde.
func OwnCredit(actor authz.Actor, who store.User) bool {
	return !actor.IsAnonymous() && (actor.ID == who.ID || who.Kind == "agent" && who.ResponsibleUserID != nil && *who.ResponsibleUserID == actor.ID)
}

// creditAccount es la cuenta de ese nombre, tenga o no perfil visible. Quien llama decide qué puede saber actor de ella.
func (s *Service) creditAccount(ctx context.Context, handle string) (store.User, error) {
	who, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && who.QuarantinedAt.Valid {
		return store.User{}, ErrNoCreditAccount
	}
	return who, err
}

// AddCredit anota la ayuda de handle. Quien llama ya comprobó que actor puede cambiar los ajustes de p.
func (s *Service) AddCredit(ctx context.Context, actor authz.Actor, p store.Project, handle, kind string) (store.User, error) {
	var none store.User
	kind, ok := CreditKind(kind)
	if !ok {
		return none, campoerr.Con(userError{textos.ComunidadDominioTiposAyuda}, campoerr.Dato{Field: "kind", Allowed: CreditKinds})
	}
	who, err := s.creditAccount(ctx, handle)
	if err != nil {
		return none, err
	}
	if !OwnCredit(actor, who) && (who.DisabledAt.Valid || !s.CanSeeProfile(ctx, actor, who)) {
		return none, ErrNoCreditAccount
	}
	me, err := s.q.GetUser(ctx, actor.ID)
	if err != nil {
		return none, err
	}
	var blocked bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = $1 AND b.user_id IN ($2, $3) AND (b.expires_at IS NULL OR b.expires_at > now()))
		OR EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = $4 AND b.user_id IN ($2, $3))
		OR EXISTS (SELECT 1 FROM user_blocks b WHERE (b.blocker_id = $5 AND b.blocked_id = $3) OR (b.blocker_id = $3 AND b.blocked_id = $5))`,
		p.ID, who.ID, Root(who), p.OrgID, Root(me)).Scan(&blocked); err != nil {
		return none, err
	}
	if blocked {
		return none, userError{textos.ComunidadDominioNoAnotarCuenta}
	}
	var declined bool
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(bool_or(user_id = $2 AND declined_at IS NOT NULL), false), count(*) FROM help_credits WHERE project_id = $1`,
		p.ID, who.ID).Scan(&declined, &total); err != nil {
		return none, err
	}
	switch {
	case declined:
		return none, ErrCreditDeclined
	case total >= MaxCredits:
		return none, userError{textos.ComunidadDominioDemasiadasAyudas}
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO help_credits (project_id, user_id, kind, recorded_by) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		p.ID, who.ID, kind, actor.ID)
	if err != nil {
		return none, err
	}
	if tag.RowsAffected() == 0 {
		return none, userError{textos.ComunidadDominioYaAnotado}
	}
	s.tellCredited(ctx, actor, p, who, kind)
	return who, nil
}

// RemoveCredit quita lo anotado a handle. Si es cosa de actor, se quita entero (declined) y queda marcado para que no se vuelva a
// anotar; si no, lo borra quien mantiene (maintains), una clase o todas (kind vacío).
func (s *Service) RemoveCredit(ctx context.Context, actor authz.Actor, p store.Project, handle, kind string, maintains bool) (declined bool, err error) {
	if kind != "" {
		var ok bool
		if kind, ok = CreditKind(kind); !ok {
			return false, ErrNoCredit
		}
	}
	who, err := s.creditAccount(ctx, handle)
	if err != nil {
		return false, err
	}
	own := OwnCredit(actor, who)
	var n int64
	switch {
	case own:
		tag, e := s.pool.Exec(ctx, `UPDATE help_credits SET declined_at = now() WHERE project_id = $1 AND user_id = $2 AND declined_at IS NULL`, p.ID, who.ID)
		n, err = tag.RowsAffected(), e
	case maintains:
		tag, e := s.pool.Exec(ctx, `DELETE FROM help_credits WHERE project_id = $1 AND user_id = $2 AND ($3 = '' OR kind = $3) AND declined_at IS NULL`, p.ID, who.ID, kind)
		n, err = tag.RowsAffected(), e
	default:
		return false, ErrCreditNotYours
	}
	if err == nil && n == 0 {
		err = ErrNoCredit
	}
	return own, err
}

// RestoreCredits vuelve a enseñar lo que la cuenta había quitado. Solo una persona, sobre lo suyo o lo de su agente.
func (s *Service) RestoreCredits(ctx context.Context, actor authz.Actor, p store.Project, handle string) error {
	who, err := s.creditAccount(ctx, handle)
	if err != nil {
		return err
	}
	if !actor.IsHuman() || !OwnCredit(actor, who) {
		return ErrCreditNotYours
	}
	tag, err := s.pool.Exec(ctx, `UPDATE help_credits SET declined_at = NULL WHERE project_id = $1 AND user_id = $2 AND declined_at IS NOT NULL`, p.ID, who.ID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoCredit
	}
	return err
}

// AccountCredit es lo anotado a una cuenta en un proyecto.
type AccountCredit struct {
	Project  uuid.UUID
	Kinds    []string
	Declined bool // la cuenta se quitó (solo se pide para ella)
}

// AccountCredits es lo anotado a who en los proyectos de visible (los que quien mira puede leer). declined: también lo que quitó,
// que solo se enseña a quien decide sobre ello.
func (s *Service) AccountCredits(ctx context.Context, who store.User, visible []uuid.UUID, declined bool) ([]AccountCredit, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT h.project_id, array_agg(h.kind), bool_and(h.declined_at IS NOT NULL)
		FROM help_credits h JOIN projects p ON p.id = h.project_id
		WHERE h.user_id = $1 AND h.project_id = ANY($2) AND (h.declined_at IS NULL OR $3)
		  AND NOT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = h.project_id AND b.user_id IN ($1, $4) AND (b.expires_at IS NULL OR b.expires_at > now()))
		  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = p.org_id AND b.user_id IN ($1, $4))
		GROUP BY h.project_id ORDER BY max(h.created_at) DESC, h.project_id LIMIT 100`, who.ID, visible, declined, Root(who))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AccountCredit, error) {
		var c AccountCredit
		var kinds []string
		err := row.Scan(&c.Project, &kinds, &c.Declined)
		c.Kinds = orderedCredits(kinds)
		return c, err
	})
}

// CreditRow es lo anotado a una cuenta en un proyecto, para las listas de la página «Quién contribuye».
type CreditRow struct {
	Handle   string
	Kinds    []string
	Declined bool
}

// CreditList es lo anotado en el proyecto. of nil: todo lo que se enseña (para quien mantiene). Con of: solo lo de esa cuenta y sus
// agentes, también lo que quitó.
func (s *Service) CreditList(ctx context.Context, project uuid.UUID, of *uuid.UUID) ([]CreditRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.handle, array_agg(h.kind), bool_and(h.declined_at IS NOT NULL)
		FROM help_credits h JOIN users u ON u.id = h.user_id
		WHERE h.project_id = $1 AND u.quarantined_at IS NULL
		  AND CASE WHEN $2::uuid IS NULL THEN h.declined_at IS NULL AND u.disabled_at IS NULL
		      ELSE u.id = $2 OR (u.kind = 'agent' AND u.responsible_user_id = $2) END
		GROUP BY u.id, u.handle ORDER BY u.handle LIMIT $3`, project, of, MaxCredits)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CreditRow, error) {
		var c CreditRow
		var kinds []string
		err := row.Scan(&c.Handle, &kinds, &c.Declined)
		c.Kinds = orderedCredits(kinds)
		return c, err
	})
}

// tellCredited deja un aviso en la bandeja de quien recibe el reconocimiento (o de quien responde por su agente), para que sepa
// que puede quitarse. Si falla se apunta y no deshace nada.
func (s *Service) tellCredited(ctx context.Context, actor authz.Actor, p store.Project, who store.User, kind string) {
	to := who.ID
	if who.Kind == "agent" {
		if who.ResponsibleUserID == nil {
			return
		}
		to = *who.ResponsibleUserID
	}
	if to == actor.ID {
		return
	}
	err := func() error {
		sees, err := notify.NewReader(s.q).UserSees(ctx, to, string(notify.KindCredit), p.ID)
		if err != nil || !sees {
			return err
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: to, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			return nil
		}
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return err
		}
		name := org.Slug + "/" + p.Slug
		pid := p.ID
		subject, href := "reconocimiento @"+who.Handle, "/"+name+"/comunidad/gente"
		lang := ctx // el aviso va en el idioma de quien lo recibe
		if u, err := s.q.GetUser(ctx, to); err == nil {
			lang = idioma.Con(ctx, u.Language)
		}
		title := textos.ComunidadDominioAvisoReconocimiento.T(lang, name, who.Handle, CreditNameIn(lang, kind))
		body := textos.ComunidadDominioAvisoReconocimientoCuerpo.T(lang)
		_, err = s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: to, ProjectID: &pid, Kind: string(notify.KindCredit),
			Subject: subject, Title: title, Body: body, Href: href, Detail: []byte("{}")})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: to, ProjectID: &pid, Kind: string(notify.KindCredit),
				Urgency: string(notify.Summary), Subject: subject, Title: title, Body: body, Href: href, Detail: []byte("{}")})
		}
		return err
	}()
	if err != nil {
		slog.WarnContext(ctx, "comunidad: no se pudo avisar de un reconocimiento", "proyecto", p.ID, "error", err)
	}
}
