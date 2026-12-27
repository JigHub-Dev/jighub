package community

// Ofrecerse a ayudar. Quien puede ver un proyecto que marcó que busca ayuda le dice a quien lo mantiene en qué quiere ayudar;
// quien lo mantiene contesta, acepta o rechaza. Nada de esto da permisos ni roles: si se acepta, el acceso se da después con las
// invitaciones de siempre. Apagado mientras el proyecto no lo marque. Nada se cachea. Quién puede leer, ofrecerse o contestar lo
// comprueba quien llama (web y API) con authz; aquí van la marca, los bloqueos, los límites de interacción y los topes.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxHelpText y MaxHelpArea son los caracteres del texto (y de la respuesta) y del área.
	MaxHelpText = 500
	MaxHelpArea = 80
	// MaxHelpOpenPerAccount son los ofrecimientos sin decidir de una persona con sus agentes; MaxHelpPerDay, los que puede
	// hacer en un día, contando los retirados; MaxHelpOpenPerProject, los que un proyecto tiene esperando.
	MaxHelpOpenPerAccount = 5
	MaxHelpPerDay         = 10
	MaxHelpOpenPerProject = 100
	// helpRetryDays son los días que hay que esperar para volver a ofrecerse al proyecto que dijo que no.
	helpRetryDays = 7
)

// Estados de un ofrecimiento.
const (
	HelpPending   = "pendiente"
	HelpAccepted  = "aceptada"
	HelpRejected  = "rechazada"
	HelpWithdrawn = "retirada"
)

// Decisiones de quien mantiene; vacío es solo contestar.
const (
	HelpAccept = "aceptar"
	HelpReject = "rechazar"
)

// Códigos de lo que frena un ofrecimiento (GateCode).
const (
	CodeHelpOff   = "help_off"
	CodeHelpOpen  = "help_open"
	CodeHelpLimit = "help_limit"
	CodeHelpOwn   = "help_own_project"
)

// ErrNoHelpOffer: no hay un ofrecimiento abierto sobre el que actuar.
var ErrNoHelpOffer = userError{textos.ComunidadDominioOfertaNoAbierta}

// HelpOfferInput es lo que escribe quien se ofrece.
type HelpOfferInput struct {
	Area  string
	Issue int // 0: ninguno
	Text  string
}

// HelpOffer es un ofrecimiento.
type HelpOffer struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	RootID      uuid.UUID
	Handle      string
	DisplayName string
	Agent       bool
	Responsible string // quien responde por el agente
	Area        string
	Issue       int
	Text        string
	Status      string
	Reply       string
	RepliedBy   string
	CreatedAt   time.Time
	RepliedAt   *time.Time
	DecidedAt   *time.Time
	Hidden      bool // lo ocultó quien modera: no se borra y puede volver
}

// Open dice si sigue sin decidir.
func (o HelpOffer) Open() bool { return o.Status == HelpPending }

// AsksForHelp dice si el proyecto marcó que busca ayuda.
func (s *Service) AsksForHelp(ctx context.Context, p store.Project) (on bool, err error) {
	err = s.pool.QueryRow(rls.WithOrg(ctx, p.OrgID), `SELECT EXISTS (SELECT 1 FROM project_help_wanted WHERE project_id = $1)`, p.ID).Scan(&on)
	return on, err
}

// SetAsksForHelp marca o desmarca que el proyecto busca ayuda. Quien llama ya comprobó que puede cambiar sus ajustes.
func (s *Service) SetAsksForHelp(ctx context.Context, p store.Project, by store.User, on bool) error {
	ctx = rls.WithOrg(ctx, p.OrgID)
	if !on {
		_, err := s.pool.Exec(ctx, `DELETE FROM project_help_wanted WHERE project_id = $1`, p.ID)
		return err
	}
	if p.ArchivedAt.Valid {
		return userError{textos.ComunidadDominioOfertaArchivadoNoBusca}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO project_help_wanted (project_id, marked_by) VALUES ($1, $2) ON CONFLICT (project_id) DO NOTHING`, p.ID, by.ID)
	return err
}

// OfferHelp guarda el ofrecimiento de u y avisa a quien mantiene. Quien llama ya comprobó que u puede ver el proyecto y comentar.
func (s *Service) OfferHelp(ctx context.Context, p store.Project, u store.User, in HelpOfferInput) (HelpOffer, error) {
	var none HelpOffer
	area, text := strings.TrimSpace(in.Area), strings.TrimSpace(in.Text)
	switch {
	case p.ArchivedAt.Valid:
		return none, userError{textos.ComunidadDominioOfertaArchivadoNoRecibe}
	case text == "":
		return none, userError{textos.ComunidadDominioOfertaEnQue}
	case utf8.RuneCountInString(text) > MaxHelpText:
		return none, userError{textos.ComunidadDominioOfertaTexto}
	case utf8.RuneCountInString(area) > MaxHelpArea || strings.ContainsAny(area, "\r\n"):
		return none, userError{textos.ComunidadDominioOfertaArea}
	case in.Issue < 0 || in.Issue > math.MaxInt32:
		return none, userError{textos.ComunidadDominioOfertaNumeroTarea}
	}
	asks, err := s.AsksForHelp(ctx, p)
	if err != nil {
		return none, err
	}
	if !asks {
		return none, gateErr(CodeHelpOff, textos.ComunidadDominioOfertaSinMarca)
	}
	blocked, err := s.BlockedInProject(ctx, p.ID, u)
	if err != nil {
		return none, err
	}
	if blocked {
		return none, gateErr(CodeBlockedInProject, textos.ComunidadDominioOfertaLimitada)
	}
	if err := s.Gate(ctx, p, u, ActComment); err != nil {
		return none, err
	}
	root := Root(u)
	person, err := s.q.GetUser(ctx, root)
	if err != nil {
		return none, err
	}
	// Se pregunta por la persona responsable, sin el recorte de la sesión de quien llama.
	if _, maintains := s.accessOf(authz.WithSession(ctx, nil), person, p); maintains {
		return none, gateErr(CodeHelpOwn, textos.ComunidadDominioOfertaPropia)
	}
	var issue *int32
	if in.Issue > 0 {
		n := int32(in.Issue)
		var there bool
		if err := s.pool.QueryRow(rls.WithOrg(ctx, p.OrgID), `SELECT EXISTS (SELECT 1 FROM issues WHERE project_id = $1 AND number = $2)`, p.ID, n).Scan(&there); err != nil {
			return none, err
		}
		if !there {
			return none, userError{textos.ComunidadDominioOfertaTareaNoExiste}
		}
		issue = &n
	}
	id, err := s.saveHelpOffer(ctx, p, u.ID, root, area, issue, text)
	if err != nil {
		return none, err
	}
	o, err := s.HelpOfferByID(ctx, p, id)
	if err != nil {
		return none, err
	}
	s.noticeHelpOffer(ctx, p, o)
	return o, nil
}

// saveHelpOffer comprueba los topes y guarda, con un cerrojo por cuenta. Los topes de una cuenta cuentan en todas las
// organizaciones, así que va en mantenimiento y cada consulta filtra por la cuenta o el proyecto.
func (s *Service) saveHelpOffer(ctx context.Context, p store.Project, user, root uuid.UUID, area string, issue *int32, text string) (uuid.UUID, error) {
	all := rls.Maintenance(ctx, "ofrecimientos de ayuda: los topes de una cuenta cuentan en todas las organizaciones") // idioma: no
	tx, err := s.pool.Begin(all)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(all) }()
	if _, err := tx.Exec(all, `SELECT pg_advisory_xact_lock(hashtextextended('help_offers:' || $1::text, 0))`, root.String()); err != nil {
		return uuid.Nil, err
	}
	var open, today, here, refused, waiting int
	err = tx.QueryRow(all, `SELECT
			count(*) FILTER (WHERE o.status = 'pendiente' AND q.archived_at IS NULL AND q.quarantined_at IS NULL)::int,
			count(*) FILTER (WHERE o.created_at > now() - interval '24 hours')::int,
			count(*) FILTER (WHERE o.project_id = $2 AND o.status = 'pendiente')::int,
			count(*) FILTER (WHERE o.project_id = $2 AND o.status = 'rechazada' AND o.decided_at > now() - make_interval(days => $3::int))::int
		FROM help_offers o JOIN projects q ON q.id = o.project_id WHERE o.root_id = $1`, root, p.ID, helpRetryDays).Scan(&open, &today, &here, &refused)
	if err != nil {
		return uuid.Nil, err
	}
	if err := tx.QueryRow(all, `SELECT count(*)::int FROM help_offers WHERE project_id = $1 AND status = 'pendiente' AND hidden_at IS NULL`, p.ID).Scan(&waiting); err != nil {
		return uuid.Nil, err
	}
	switch {
	case here > 0:
		return uuid.Nil, gateErr(CodeHelpOpen, textos.ComunidadDominioOfertaYaAbiertaAgentes)
	case refused > 0:
		return uuid.Nil, gateErr(CodeHelpLimit, textos.ComunidadDominioOfertaRechazadaHacePoco)
	case open >= MaxHelpOpenPerAccount:
		return uuid.Nil, gateErr(CodeHelpLimit, textos.ComunidadDominioOfertaTope5)
	case today >= MaxHelpPerDay:
		return uuid.Nil, gateErr(CodeHelpLimit, textos.ComunidadDominioOfertaMax10)
	case waiting >= MaxHelpOpenPerProject:
		return uuid.Nil, gateErr(CodeHelpLimit, textos.ComunidadDominioOfertaProyectoSaturado)
	}
	var id uuid.UUID
	err = tx.QueryRow(all, `INSERT INTO help_offers (project_id, user_id, root_id, area, issue_number, body)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, p.ID, user, root, area, issue, text).Scan(&id)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return uuid.Nil, gateErr(CodeHelpOpen, textos.ComunidadDominioOfertaYaAbierta)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return id, tx.Commit(all)
}

const helpOfferSelect = `SELECT o.id, o.user_id, o.root_id, u.handle, u.display_name, u.kind = 'agent',
		CASE WHEN o.user_id <> o.root_id THEN r.handle ELSE '' END, o.area, coalesce(o.issue_number, 0)::int, o.body, o.status, o.reply,
		coalesce(b.handle, ''), o.created_at, o.replied_at, o.decided_at, o.hidden_at IS NOT NULL
	FROM help_offers o
	JOIN users u ON u.id = o.user_id
	JOIN users r ON r.id = o.root_id
	LEFT JOIN users b ON b.id = o.replied_by`

func scanHelpOffer(row pgx.Row) (HelpOffer, error) {
	var o HelpOffer
	err := row.Scan(&o.ID, &o.UserID, &o.RootID, &o.Handle, &o.DisplayName, &o.Agent, &o.Responsible, &o.Area, &o.Issue, &o.Text,
		&o.Status, &o.Reply, &o.RepliedBy, &o.CreatedAt, &o.RepliedAt, &o.DecidedAt, &o.Hidden)
	return o, err
}

// HelpOfferByID es un ofrecimiento del proyecto. Quien llama comprueba que quien mira es quien lo hizo o quien mantiene.
func (s *Service) HelpOfferByID(ctx context.Context, p store.Project, id uuid.UUID) (HelpOffer, error) {
	o, err := scanHelpOffer(s.pool.QueryRow(rls.WithOrg(ctx, p.OrgID), helpOfferSelect+` WHERE o.project_id = $1 AND o.id = $2`, p.ID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// MyHelpOffer es el último ofrecimiento no retirado de u en el proyecto (una persona ve también los de sus agentes); nil si no hay.
func (s *Service) MyHelpOffer(ctx context.Context, p store.Project, u store.User) (*HelpOffer, error) {
	o, err := scanHelpOffer(s.pool.QueryRow(rls.WithOrg(ctx, p.OrgID), helpOfferSelect+` WHERE o.project_id = $1 AND (o.user_id = $2 OR o.root_id = $2)
		AND o.status <> 'retirada' ORDER BY (o.status = 'pendiente') DESC, o.created_at DESC LIMIT 1`, p.ID, u.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// HelpOffers son los ofrecimientos del proyecto para quien lo mantiene, los abiertos primero. No salen los retirados, los de
// cuentas desactivadas o bloqueadas (en el proyecto o en su organización) ni los de quien tiene un bloqueo personal con viewer.
func (s *Service) HelpOffers(ctx context.Context, p store.Project, viewer store.User) ([]HelpOffer, error) {
	rows, err := s.pool.Query(rls.WithOrg(ctx, p.OrgID), helpOfferSelect+` WHERE o.project_id = $1 AND o.status <> 'retirada'
		AND u.deleted_at IS NULL AND u.disabled_at IS NULL AND r.deleted_at IS NULL AND r.disabled_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM project_blocks pb WHERE pb.project_id = o.project_id AND pb.user_id IN (o.user_id, o.root_id)
			AND (pb.expires_at IS NULL OR pb.expires_at > now()))
		AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = o.org_id AND ob.user_id IN (o.user_id, o.root_id))
		AND NOT EXISTS (SELECT 1 FROM user_blocks ub WHERE (ub.blocker_id = $2 AND ub.blocked_id = o.root_id)
			OR (ub.blocker_id = o.root_id AND ub.blocked_id = $2))
		ORDER BY (o.status = 'pendiente') DESC, o.created_at DESC LIMIT 200`, p.ID, Root(viewer))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HelpOffer
	for rows.Next() {
		o, err := scanHelpOffer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// WithdrawHelp retira el ofrecimiento abierto: un agente solo el suyo; una persona, el suyo o el de sus agentes.
func (s *Service) WithdrawHelp(ctx context.Context, p store.Project, u store.User) error {
	tag, err := s.pool.Exec(rls.WithOrg(ctx, p.OrgID), `UPDATE help_offers SET status = 'retirada', decided_at = now()
		WHERE project_id = $1 AND status = 'pendiente' AND (user_id = $2 OR root_id = $2)`, p.ID, u.ID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoHelpOffer
	}
	return err
}

// ReplyHelp contesta un ofrecimiento abierto y, con decision, lo acepta o lo rechaza. Aceptar no da ningún acceso. Quien llama
// ya comprobó que by mantiene el proyecto; decidir es de una persona.
func (s *Service) ReplyHelp(ctx context.Context, p store.Project, by store.User, id uuid.UUID, reply, decision string) (HelpOffer, error) {
	var none HelpOffer
	reply = strings.TrimSpace(reply)
	switch {
	case decision != "" && decision != HelpAccept && decision != HelpReject:
		return none, userError{textos.ComunidadDominioOfertaDecision}
	case decision != "" && by.Kind == "agent":
		return none, userError{textos.ComunidadDominioOfertaDecidePersona}
	case decision == "" && reply == "":
		return none, userError{textos.ComunidadDominioOfertaEscribeRespuesta}
	case utf8.RuneCountInString(reply) > MaxHelpText:
		return none, userError{textos.ComunidadDominioOfertaRespuestaMax}
	}
	status := HelpPending
	switch decision {
	case HelpAccept:
		status = HelpAccepted
	case HelpReject:
		status = HelpRejected
	}
	tag, err := s.pool.Exec(rls.WithOrg(ctx, p.OrgID), `UPDATE help_offers SET reply = CASE WHEN $3::text = '' THEN reply ELSE $3::text END,
			replied_by = $4, replied_at = now(), status = $5::text, decided_at = CASE WHEN $5::text = 'pendiente' THEN NULL ELSE now() END
		WHERE id = $1 AND project_id = $2 AND status = 'pendiente' AND hidden_at IS NULL`, id, p.ID, reply, by.ID, status)
	if err != nil {
		return none, err
	}
	if tag.RowsAffected() == 0 {
		return none, ErrNoHelpOffer
	}
	o, err := s.HelpOfferByID(ctx, p, id)
	if err != nil {
		return none, err
	}
	s.noticeHelpAnswer(ctx, p, by, o)
	return o, nil
}

// SetHelpOfferHidden oculta o vuelve a enseñar un ofrecimiento. Quien llama ya comprobó que by puede moderar. Ocultar no
// borra nada; quien lo escribió no deshace lo que ocultó otra persona. La retirada y su aviso los pone la base.
func (s *Service) SetHelpOfferHidden(ctx context.Context, p store.Project, id, by uuid.UUID, hide bool) (changed bool, err error) {
	ctx = rls.WithOrg(ctx, p.OrgID)
	tag, err := s.pool.Exec(ctx, `UPDATE help_offers SET hidden_at = CASE WHEN $3::boolean THEN now() END, hidden_by = CASE WHEN $3::boolean THEN $4::uuid END
		WHERE id = $1 AND project_id = $2 AND (hidden_at IS NULL) = $3::boolean
		AND ($3::boolean OR hidden_by = $4::uuid OR (user_id <> $4::uuid AND root_id <> $4::uuid))`, id, p.ID, hide, by)
	if err != nil || tag.RowsAffected() > 0 {
		return err == nil, err
	}
	if _, err := s.HelpOfferByID(ctx, p, id); err != nil {
		return false, err
	}
	return false, nil
}

// ---------- avisos dentro de jighub, sin correo ----------

const helpNoticeKind = "ofrecimiento"

// noticeHelpOffer avisa a quien mantiene. Un fallo se apunta: el ofrecimiento ya está guardado.
func (s *Service) noticeHelpOffer(ctx context.Context, p store.Project, o HelpOffer) {
	ctx = rls.WithOrg(ctx, p.OrgID)
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("comunidad: no se pudo avisar de un ofrecimiento", "proyecto", p.ID, "error", err)
		return
	}
	people, err := s.q.ListProjectOwnModerators(ctx, store.ListProjectOwnModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		slog.Warn("comunidad: no se pudo saber a quién avisar de un ofrecimiento", "proyecto", p.ID, "error", err)
		return
	}
	full := org.Slug + "/" + p.Slug
	for _, m := range people {
		if m == o.UserID || m == o.RootID {
			continue
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: m, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) || level == string(notify.LevelSilent) {
			continue
		}
		if blocked, err := s.q.BlocksBetween(ctx, store.BlocksBetweenParams{RootA: []uuid.UUID{m}, RootB: []uuid.UUID{o.RootID}}); err != nil || blocked {
			continue
		}
		title := func(ctx context.Context) string {
			return textos.ComunidadDominioOfrecimientoNuevo.T(ctx, full, o.Handle)
		}
		s.helpNotice(ctx, m, p, "ofrecimiento:"+o.RootID.String(), title, "/"+full+"/ofrecimientos", o.Handle)
	}
}

// noticeHelpAnswer avisa a la persona que se ofreció (o a la responsable del agente).
func (s *Service) noticeHelpAnswer(ctx context.Context, p store.Project, by store.User, o HelpOffer) {
	ctx = rls.WithOrg(ctx, p.OrgID)
	if blocked, err := s.q.BlocksBetween(ctx, store.BlocksBetweenParams{RootA: []uuid.UUID{Root(by)}, RootB: []uuid.UUID{o.RootID}}); err != nil || blocked || o.RootID == by.ID {
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("comunidad: no se pudo avisar de la respuesta a un ofrecimiento", "proyecto", p.ID, "error", err)
		return
	}
	full := org.Slug + "/" + p.Slug
	what := textos.ComunidadDominioOfrecimientoContestado
	switch o.Status {
	case HelpAccepted:
		what = textos.ComunidadDominioOfrecimientoAceptado
	case HelpRejected:
		what = textos.ComunidadDominioOfrecimientoRechazado
	}
	title := func(ctx context.Context) string { return what.T(ctx, full) }
	s.helpNotice(ctx, o.RootID, p, "ofrecimiento-respuesta:"+o.ID.String(), title, "/"+full+"/ofrecimientos", by.Handle)
}

// helpNotice deja un aviso en la bandeja, marcado como ya enviado para que no salga por correo. Con uno sin terminar del mismo
// asunto, lo renueva en lugar de sumar otro: retirar y volver a ofrecerse no llena la bandeja.
func (s *Service) helpNotice(ctx context.Context, to uuid.UUID, p store.Project, subject string, titleIn func(context.Context) string, href, by string) {
	lang := ctx // el aviso va en el idioma de quien lo recibe
	if u, err := s.q.GetUser(ctx, to); err == nil {
		lang = idioma.Con(ctx, u.Language)
	}
	title := titleIn(lang)
	raw, err := json.Marshal(map[string]any{"por": by})
	if err != nil {
		return
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	tag, err := s.pool.Exec(ctx, `UPDATE notifications SET title = $4, href = $5, detail = $6, updated_at = now(),
			state = CASE WHEN state = 'vista' THEN 'nueva' ELSE state END
		WHERE user_id = $1 AND project_id = $2 AND kind = '`+helpNoticeKind+`' AND subject = $3 AND state <> 'hecha'`, to, p.ID, subject, title, href, raw)
	if err == nil && tag.RowsAffected() == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href, detail, emailed_at)
			VALUES ($1, $2, '`+helpNoticeKind+`', 'inmediata', $3, $4, $5, $6, now())`, to, p.ID, subject, title, href, raw)
	}
	if err != nil {
		slog.Warn("comunidad: no se pudo dejar el aviso de un ofrecimiento", "proyecto", p.ID, "error", err)
	}
}
