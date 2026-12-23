package conv

// Cola de primera contribución retenida (/ayuda/comunidad). Con la opción puesta en un proyecto o en su organización (apagada
// por omisión), el comentario, el issue, la discusión o la propuesta de quien nunca ha participado en él no se guarda en
// conv_comments, issues, discussions ni proposals: espera en
// held_contributions hasta que una persona que mantiene lo aprueba. Así ninguna lectura tiene que saber de la cola: lo retenido
// no se lista, no se busca, no se cuenta, no avisa, no sale en webhooks ni exportaciones y no cierra nada. Al aprobarlo se crea
// por el camino de siempre (AddComment, issues.Create, community.OpenDiscussion, proposals.Create), firmado por su autor, y es entonces cuando pasa todo lo demás.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Topes de la cola: sin ellos sería el sitio donde volcar lo que la retención impide publicar.
const (
	MaxHeldPerPerson     = 3   // en espera a la vez por persona (con sus agentes) y proyecto
	MaxRejectedPerPerson = 5   // rechazados en 30 días a partir de los cuales ya no se admite más
	MaxHeldPerProject    = 200 // en espera a la vez en un proyecto
)

// HeldError dice que lo escrito no se publicó porque quedó en la cola. No es un fallo: quien llama debe contarlo tal cual.
type HeldError struct {
	ID   uuid.UUID
	Base string // ruta del proyecto, para llevar a la página de la cola
}

func (e *HeldError) Error() string {
	return "tu texto quedó en espera: es tu primera contribución a este proyecto y la revisa quien lo mantiene antes de que se vea. No lo mandes otra vez"
}

var (
	// ErrHeldImages: quien revisa no ve una imagen sin publicar y la limpieza la borraría antes de aprobar.
	ErrHeldImages = errors.New("tu primera contribución a este proyecto la revisa quien lo mantiene antes de publicarse, y no puede llevar imágenes: quítalas y vuelve a mandarla")
	// ErrHeldReview: una revisión por lotes no cabe en la cola.
	ErrHeldReview = errors.New("es tu primera contribución a este proyecto: manda antes un comentario normal. Cuando lo aprueben podrás revisar línea a línea")
	// ErrHeldFull: se pasó de alguno de los topes de la cola.
	ErrHeldFull = errors.New("no caben más textos tuyos en espera en este proyecto: aguarda a que revisen los que hay")
	// ErrHeldConversion: quien todavía no ha participado no puede abrir un issue a partir de otra cosa (no sabría volver).
	ErrHeldConversion = errors.New("es tu primera contribución a este proyecto: abre el issue desde la lista de issues para que lo revise quien lo mantiene")
	// ErrHeldBig: la primera propuesta es demasiado grande para esperar en la cola.
	ErrHeldBig = errors.New("es tu primera contribución a este proyecto y la revisa quien lo mantiene antes de publicarse: la propuesta no puede pasar de 256 KiB entre lo que cambia y su diff. Manda antes un cambio más pequeño o un issue")
	// ErrHeldDecided: otra persona ya decidió, o no existe.
	ErrHeldDecided = errors.New("ese texto ya no está en la cola: recarga la página")
)

// IsHeld dice si err es alguno de los «no» (o el «en espera») de la cola: su texto es para quien escribe.
func IsHeld(err error) bool {
	var h *HeldError
	return errors.As(err, &h) || errors.Is(err, ErrHeldImages) || errors.Is(err, ErrHeldReview) || errors.Is(err, ErrHeldFull) ||
		errors.Is(err, ErrHeldDecided) || errors.Is(err, ErrHeldConversion) || errors.Is(err, ErrHeldBig)
}

// HeldExtra es lo que hace falta, además del texto, para crear lo aprobado.
type HeldExtra struct {
	Thread *uuid.UUID `json:"thread,omitempty"`
	Anchor *Anchor    `json:"anchor,omitempty"`
	Issue  *HeldIssue `json:"issue,omitempty"`
	// Discussion son los datos de una discusión en espera.
	Discussion *HeldDiscussion `json:"discussion,omitempty"`
	// Proposal son los datos de una propuesta en espera.
	Proposal *HeldProposal `json:"proposal,omitempty"`
}

// MaxHeldProposal es lo que puede pesar una propuesta en espera: lo que manda más el diff que se revisa. La cola se lee
// entera (MaxHeldListed filas), así que cada una es pequeña.
const MaxHeldProposal = 256 << 10

// HeldProposal es lo que hace falta, además del título y la descripción, para abrir lo aprobado (proposals.Input), y el
// diff que ve quien revisa (Changes).
type HeldProposal struct {
	BaseTx       uint64       `json:"base_tx"`
	On           int          `json:"on,omitempty"`
	Draft        bool         `json:"draft,omitempty"`
	Patch        string       `json:"patch,omitempty"`
	Files        []HeldFile   `json:"files,omitempty"`
	AllowSecrets []string     `json:"allow_secrets,omitempty"`
	Source       *HeldSource  `json:"source,omitempty"`
	Changes      []HeldChange `json:"changes,omitempty"`
}

// HeldFile es un archivo de la propuesta, como proposals.FileInput.
type HeldFile struct {
	Path       string `json:"path"`
	Content    []byte `json:"content,omitempty"`
	Delete     bool   `json:"delete,omitempty"`
	Executable bool   `json:"executable,omitempty"`
	SetMode    bool   `json:"set_mode,omitempty"`
}

// HeldSource es el origen de una propuesta desde un derivado, como proposals.SourceInput.
type HeldSource struct {
	Project uuid.UUID `json:"project"`
	Org     uuid.UUID `json:"org"`
	Trunk   string    `json:"trunk,omitempty"`
	From    uint64    `json:"from"`
	To      uint64    `json:"to"`
	Consent bool      `json:"consent,omitempty"`
}

// HeldChange es un archivo tal como lo ve quien revisa.
type HeldChange struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Diff    string `json:"diff,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
}

// HeldDiscussion son los campos de una discusión en espera, además del título y el texto (community.NewDiscussion).
type HeldDiscussion struct {
	Category string   `json:"category"`
	Options  []string `json:"options,omitempty"`   // de una encuesta
	Closes   string   `json:"closes_at,omitempty"` // fecha de cierre de la encuesta
	Multiple bool     `json:"multiple,omitempty"`  // la encuesta admite varias respuestas
}

// HeldIssue son los campos de un issue en espera (los de issues.CreateInput).
type HeldIssue struct {
	Kind      string      `json:"kind,omitempty"`
	Labels    []uuid.UUID `json:"labels,omitempty"`
	Assignees []string    `json:"assignees,omitempty"`
	Milestone *uuid.UUID  `json:"milestone,omitempty"`
	Type      *uuid.UUID  `json:"type,omitempty"`
	Estimate  string      `json:"estimate,omitempty"`
	Due       string      `json:"due,omitempty"`
}

// Tipos de lo retenido y estados de la cola.
const (
	HeldKindIssue      = "issue"
	HeldKindComment    = "comment"
	HeldKindDiscussion = "discussion"
	HeldKindProposal   = "proposal"

	HeldPending  = "pending"
	HeldApproved = "approved"
	HeldRejected = "rejected"
)

// Held es una fila de la cola. Aprobada, se queda sin título ni texto: están en lo que se creó.
type Held struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	AuthorID    uuid.UUID
	Author      string
	AuthorKind  string // users.kind: person | agent
	Kind        string // issue | comment | discussion | proposal
	SubjectKind string
	SubjectKey  string
	Title       string
	Body        string
	Extra       HeldExtra
	State       string
	Note        string
	Result      string
	DecidedBy   string
	CreatedAt   time.Time
	DecidedAt   *time.Time
}

// Actor es quien escribió lo retenido, como se firma al publicarlo.
func (h Held) Actor() Actor {
	a := User(h.AuthorID, h.Author)
	if h.AuthorKind == "agent" {
		a.Kind = "agent"
	}
	return a
}

func (s *Service) heldDB() db.Joined { return db.Joined{Pool: s.pool} }

// HoldEnabled dice si el proyecto retiene las primeras contribuciones: own, puesto en él; org, puesto en su organización para
// todos. Con cualquiera de los dos se retienen: el proyecto hereda o endurece, nunca afloja.
func (s *Service) HoldEnabled(ctx context.Context, project uuid.UUID) (own, org bool, err error) {
	err = s.heldDB().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM first_contribution_holds WHERE project_id = $1),
		EXISTS (SELECT 1 FROM org_first_contribution_holds h JOIN projects p ON p.org_id = h.org_id WHERE p.id = $1)`, project).Scan(&own, &org)
	return own, org, err
}

// OrgHoldEnabled dice si la organización retiene las primeras contribuciones en todos sus proyectos.
func (s *Service) OrgHoldEnabled(ctx context.Context, org uuid.UUID) (bool, error) {
	var on bool
	err := s.heldDB().QueryRow(rls.WithOrg(ctx, org), `SELECT EXISTS (SELECT 1 FROM org_first_contribution_holds WHERE org_id = $1)`, org).Scan(&on)
	return on, err
}

// SetOrgHold pone o quita la retención en toda la organización. Quien llama ya comprobó que by es una persona que la dirige.
// Quitarla no toca las colas ni lo que cada proyecto tenga puesto.
func (s *Service) SetOrgHold(ctx context.Context, org, by uuid.UUID, on bool) error {
	ctx = rls.WithOrg(ctx, org)
	if !on {
		_, err := s.heldDB().Exec(ctx, `DELETE FROM org_first_contribution_holds WHERE org_id = $1`, org)
		return err
	}
	_, err := s.heldDB().Exec(ctx, `INSERT INTO org_first_contribution_holds (org_id, enabled_by) VALUES ($1, $2) ON CONFLICT (org_id) DO NOTHING`, org, by)
	return err
}

// SetHold pone o quita la retención. Quien llama ya comprobó que by es una persona que mantiene el proyecto. Quitarla no toca
// la cola: lo que espera se sigue pudiendo aprobar o rechazar.
func (s *Service) SetHold(ctx context.Context, project, by uuid.UUID, on bool) error {
	if !on {
		_, err := s.heldDB().Exec(ctx, `DELETE FROM first_contribution_holds WHERE project_id = $1`, project)
		return err
	}
	_, err := s.heldDB().Exec(ctx, `INSERT INTO first_contribution_holds (project_id, enabled_by) VALUES ($1, $2) ON CONFLICT (project_id) DO NOTHING`, project, by)
	return err
}

// HeldFamily son la cuenta, quien responde por ella y los agentes de esa persona: participar y los topes son de todas juntas.
func (s *Service) HeldFamily(ctx context.Context, user uuid.UUID) (root uuid.UUID, ids []uuid.UUID, handles []string, err error) {
	rows, err := s.heldDB().Query(ctx, `
		WITH r AS (SELECT coalesce(responsible_user_id, id) AS id FROM users WHERE id = $1)
		SELECT u.id, u.handle, r.id FROM users u, r WHERE u.id = r.id OR u.responsible_user_id = r.id`, user)
	if err != nil {
		return uuid.Nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var handle string
		if err := rows.Scan(&id, &handle, &root); err != nil {
			return uuid.Nil, nil, nil, err
		}
		ids, handles = append(ids, id), append(handles, handle)
	}
	return root, ids, handles, rows.Err()
}

// Holds dice si lo que actor escriba ahora en el proyecto tiene que esperar: la opción está puesta, no tiene (ni quien responde
// por él) un rol en el proyecto y nunca participó. Participar es haber entrado un cambio, tener un issue o un comentario
// publicado o algo ya aprobado; las propuestas sin unir y las discusiones cuentan solo si son de antes de poner la opción, para
// que abrir una no sirva de atajo. Lo que escribe jighub, o un agente sin cuenta, no se retiene.
func (s *Service) Holds(ctx context.Context, p Project, actor Actor) (bool, error) {
	if s.pool == nil || actor.Kind == "system" || actor.UserID == nil || releaseFrom(ctx) != nil {
		return false, nil
	}
	// Desde cuándo: lo primero que se puso, en el proyecto o en la organización (LEAST no cuenta los nulos).
	var since *time.Time
	if err := s.heldDB().QueryRow(ctx, `SELECT LEAST((SELECT enabled_at FROM first_contribution_holds WHERE project_id = $1),
		(SELECT h.enabled_at FROM org_first_contribution_holds h JOIN projects p ON p.org_id = h.org_id WHERE p.id = $1))`,
		p.ID).Scan(&since); err != nil || since == nil {
		return false, err
	}
	root, family, handles, err := s.HeldFamily(ctx, *actor.UserID)
	if err != nil {
		return false, err
	}
	mine := []uuid.UUID{*actor.UserID, root}
	for _, id := range mine {
		if s.Member != nil && s.Member(ctx, id, p.ID) {
			return false, nil
		}
	}
	if s.Moderators != nil { // quien administra la instalación modera sin tener rol
		mods, err := s.Moderators(ctx, p.ID)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(mine, func(id uuid.UUID) bool { return slices.Contains(mods, id) }) {
			return false, nil
		}
	}
	var took bool
	if err := s.heldDB().QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM issues WHERE project_id = $1 AND author_id = ANY($2))
		    OR EXISTS (SELECT 1 FROM conv_comments WHERE project_id = $1 AND author_id = ANY($2) AND role = 'comment' AND pending_by IS NULL)
		    OR EXISTS (SELECT 1 FROM held_contributions WHERE project_id = $1 AND author_id = ANY($2) AND state = 'approved')
		    OR EXISTS (SELECT 1 FROM proposals WHERE project_id = $1 AND author_id = ANY($2) AND (merged_tx IS NOT NULL OR created_at < $3))
		    OR EXISTS (SELECT 1 FROM discussions WHERE project_id = $1 AND author_id = ANY($2) AND created_at < $3)`,
		p.ID, family, *since).Scan(&took); err != nil {
		return false, err
	}
	if took {
		return false, nil
	}
	lands, err := s.q.CountLandsOfHandles(ctx, store.CountLandsOfHandlesParams{ProjectID: p.ID, Column2: handles})
	return lands == 0, err
}

// Hold guarda en la cola lo que no se publica y devuelve un *HeldError (o por qué ni siquiera cabe en la cola). Mandar dos
// veces lo mismo no lo duplica. Fuera de held_contributions solo queda el aviso a quien puede aprobar (retencion_aviso.go).
func (s *Service) Hold(ctx context.Context, p Project, actor Actor, h Held) error {
	if actor.UserID == nil {
		return errors.New("conv: falta quién escribe")
	}
	if (h.Kind != HeldKindComment || h.SubjectKind == issueSubject) && len(imageRefs(h.Body)) > 0 {
		return ErrHeldImages
	}
	extra, err := json.Marshal(h.Extra)
	if err != nil {
		return err
	}
	root, family, _, err := s.HeldFamily(ctx, *actor.UserID)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var fresh bool
	err = s.inTx(ctx, func(ctx context.Context, _ *store.Queries) error {
		fresh = false
		tx := s.heldDB()
		// En fila por persona y proyecto: dos envíos a la vez no pasan los topes ni se duplican.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "primera:"+p.ID.String()+":"+root.String()); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id FROM held_contributions WHERE project_id = $1 AND author_id = $2 AND state = 'pending'
			AND kind = $3 AND subject_kind = $4 AND subject_key = $5 AND title = $6 AND body = $7 AND extra = $8::jsonb LIMIT 1`,
			p.ID, *actor.UserID, h.Kind, h.SubjectKind, h.SubjectKey, h.Title, h.Body, string(extra)).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var waiting, rejected, all int
		if err := tx.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE state = 'pending' AND author_id = ANY($2)),
			count(*) FILTER (WHERE state = 'rejected' AND author_id = ANY($2) AND decided_at > now() - interval '30 days'),
			count(*) FILTER (WHERE state = 'pending')
			FROM held_contributions WHERE project_id = $1`, p.ID, family).Scan(&waiting, &rejected, &all); err != nil {
			return err
		}
		switch {
		case waiting >= MaxHeldPerPerson:
			return &tope.Lleno{Name: "held_texts", Limit: MaxHeldPerPerson, Used: int64(waiting), How: "Se libera cuando revisen los que hay.",
				Err: fmt.Errorf("%w (ya hay %d tuyos; caben %d a la vez, contando los de tus agentes)", ErrHeldFull, waiting, MaxHeldPerPerson)}
		case rejected >= MaxRejectedPerPerson:
			return &tope.Lleno{Name: "held_rejected", Limit: MaxRejectedPerPerson, Used: int64(rejected), How: "Cada rechazo deja de contar a los 30 días.",
				Err: fmt.Errorf("%w (te rechazaron %d en 30 días y el tope es %d: cada uno deja de contar a los 30 días)", ErrHeldFull, rejected, MaxRejectedPerPerson)}
		case all >= MaxHeldPerProject:
			return &tope.Lleno{Name: "held_texts_project", Limit: MaxHeldPerProject, How: "Se libera cuando revisen los que hay.",
				Err: fmt.Errorf("%w (el proyecto ya tiene en espera los %d que caben)", ErrHeldFull, MaxHeldPerProject)}
		}
		fresh = true
		return tx.QueryRow(ctx, `INSERT INTO held_contributions (project_id, author_id, kind, subject_kind, subject_key, title, body, extra)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb) RETURNING id`,
			p.ID, *actor.UserID, h.Kind, h.SubjectKind, h.SubjectKey, h.Title, h.Body, string(extra)).Scan(&id)
	})
	if err != nil {
		return err
	}
	if fresh {
		s.HeldNotice(ctx, p.ID, true)
	}
	return &HeldError{ID: id, Base: p.Base()}
}

// MaxHeldListed es cuántas filas de la cola se leen de una vez.
const MaxHeldListed = 200

const heldColumns = `h.id, h.project_id, h.author_id, u.handle, u.kind, h.kind, h.subject_kind, h.subject_key, h.title, h.body, h.extra,
	h.state, h.note, h.result, coalesce(d.handle, ''), h.created_at, h.decided_at
	FROM held_contributions h JOIN users u ON u.id = h.author_id LEFT JOIN users d ON d.id = h.decided_by`

func scanHeld(row pgx.Row) (Held, error) {
	var h Held
	var extra []byte
	if err := row.Scan(&h.ID, &h.ProjectID, &h.AuthorID, &h.Author, &h.AuthorKind, &h.Kind, &h.SubjectKind, &h.SubjectKey, &h.Title,
		&h.Body, &extra, &h.State, &h.Note, &h.Result, &h.DecidedBy, &h.CreatedAt, &h.DecidedAt); err != nil {
		return Held{}, err
	}
	return h, json.Unmarshal(extra, &h.Extra)
}

// HeldList es la cola de un proyecto: primero lo que espera, lo más antiguo arriba. authors limita a esas cuentas (la familia
// de quien no modera); nil son todas y solo lo pide quien modera. state vacío: cualquiera.
func (s *Service) HeldList(ctx context.Context, project uuid.UUID, authors []uuid.UUID, state string) ([]Held, error) {
	rows, err := s.heldDB().Query(ctx, `SELECT `+heldColumns+`
		WHERE h.project_id = $1 AND ($2::uuid[] IS NULL OR h.author_id = ANY($2::uuid[])) AND ($3::text = '' OR h.state = $3::text)
		ORDER BY (h.state = 'pending') DESC, CASE WHEN h.state = 'pending' THEN h.created_at END, h.created_at DESC
		LIMIT $4`, project, authors, state, MaxHeldListed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Held
	for rows.Next() {
		h, err := scanHeld(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HeldGet es una fila de la cola del proyecto; ErrNotFound si no es de él.
func (s *Service) HeldGet(ctx context.Context, project, id uuid.UUID) (Held, error) {
	h, err := scanHeld(s.heldDB().QueryRow(ctx, `SELECT `+heldColumns+` WHERE h.project_id = $1 AND h.id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Held{}, ErrNotFound
	}
	return h, err
}

// HeldCount es cuántos textos esperan en el proyecto. Solo se le enseña a quien modera.
func (s *Service) HeldCount(ctx context.Context, project uuid.UUID) (int, error) {
	var n int
	err := s.heldDB().QueryRow(ctx, `SELECT count(*) FROM held_contributions WHERE project_id = $1 AND state = 'pending'`, project).Scan(&n)
	return n, err
}

// RejectHeld saca un texto de la espera sin publicarlo. No lo borra: queda rechazado, lo siguen viendo su autor y quien modera
// y todavía se puede aprobar. Quien llama ya comprobó que by es una persona que mantiene el proyecto.
func (s *Service) RejectHeld(ctx context.Context, project, id, by uuid.UUID, note string) error {
	if r := []rune(note); len(r) > 300 {
		note = string(r[:300])
	}
	tag, err := s.heldDB().Exec(ctx, `UPDATE held_contributions SET state = 'rejected', decided_by = $3, decided_at = now(), note = $4
		WHERE project_id = $1 AND id = $2 AND state = 'pending'`, project, id, by, note)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrHeldDecided
	}
	if err == nil {
		s.HeldNotice(ctx, project, false)
	}
	return err
}

type releaseKey struct{}

type release struct {
	project, id, by uuid.UUID
	used            bool
}

// Releasing marca el contexto en el que se publica lo aprobado: no vuelve a retenerse, y la escritura que lo crea cierra la
// fila de la cola en su misma transacción (MarkReleased).
func Releasing(ctx context.Context, project, id, by uuid.UUID) context.Context {
	return context.WithValue(ctx, releaseKey{}, &release{project: project, id: id, by: by})
}

func releaseFrom(ctx context.Context) *release {
	r, _ := ctx.Value(releaseKey{}).(*release)
	return r
}

// IsReleasing dice si ctx es el de la publicación de algo aprobado.
func IsReleasing(ctx context.Context) bool { return releaseFrom(ctx) != nil }

// MarkReleased cierra, en la transacción que lleva ctx, la fila que Releasing marcó: result es el número del issue o el id del
// comentario creado. Sin marca no hace nada. Si otra petición se adelantó, falla y lo creado se deshace.
func (s *Service) MarkReleased(ctx context.Context, result string) error {
	r := releaseFrom(ctx)
	if r == nil || r.used {
		return nil
	}
	r.used = true
	tag, err := s.heldDB().Exec(ctx, `UPDATE held_contributions SET state = 'approved', decided_by = $3, decided_at = now(), result = $4,
		title = '', body = '', extra = '{}', note = ''
		WHERE project_id = $1 AND id = $2 AND state IN ('pending', 'rejected')`, r.project, r.id, r.by, result)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrHeldDecided
	}
	return err
}

// ApproveHeld publica un comentario en espera, firmado por su autor: ahora avisa, deja referencias y dispara lo que dispare.
// sub es el objeto de h. by ya se comprobó que es una persona que mantiene el proyecto. Un issue se aprueba con
// issues.Service.ApproveHeld.
func (s *Service) ApproveHeld(ctx context.Context, sub Subject, h Held, by uuid.UUID) (store.ConvComment, error) {
	if h.Kind != HeldKindComment || h.ProjectID != sub.Project.ID || h.SubjectKind != sub.Kind || h.SubjectKey != sub.Key || h.State == HeldApproved {
		return store.ConvComment{}, ErrHeldDecided
	}
	if k, ok := s.KindOf(sub.Kind); ok && k.Exists != nil {
		there, err := k.Exists(ctx, s.q, sub.Project.ID, sub.Key)
		if err != nil {
			return store.ConvComment{}, err
		}
		if !there {
			return store.ConvComment{}, ErrNotFound
		}
	}
	// Quien aprueba modera: publica también en una conversación bloqueada.
	ctx = WithModerator(Releasing(ctx, sub.Project.ID, h.ID, by))
	return s.AddComment(ctx, sub, h.Actor(), CommentInput{Body: h.Body, ThreadID: h.Extra.Thread, Anchor: h.Extra.Anchor})
}
