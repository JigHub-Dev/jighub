package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/releases"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

// Acciones de auditoría de este paquete. Nunca llevan el token ni texto libre de quien migra.
const (
	ActStarted  = "migration.started"
	ActFinished = "migration.finished"
	ActFailed   = "migration.failed"
	ActCanceled = "migration.canceled"
	ActResumed  = "migration.resumed"
)

// Estados de una migración.
const (
	StQueued   = "queued"
	StRunning  = "running"
	StWaiting  = "waiting" // espera a que el origen libere el límite de peticiones
	StDone     = "done"
	StFailed   = "failed"
	StCanceled = "canceled"
)

// Estados de una pieza.
const (
	StepPending = "pending"
	StepRunning = "running"
	StepWaiting = "waiting"
	StepDone    = "done"
	StepFailed  = "failed"
	StepSkipped = "skipped"
)

// Live dice si la migración sigue en marcha.
func Live(state string) bool { return state == StQueued || state == StRunning || state == StWaiting }

// tokenTTL es cuánto vive el token guardado si la migración no termina antes.
const tokenTTL = 24 * time.Hour

// CodeImporter es lo que la migración pide a la importación del código. *onboarding.Service lo cumple.
type CodeImporter interface {
	StartImport(ctx context.Context, c accounts.Caller, in onboarding.ImportRequest) (store.ProjectImport, error)
	Resume(ctx context.Context, c accounts.Caller, id uuid.UUID, token string) (store.ProjectImport, error)
	Cancel(ctx context.Context, c accounts.Caller, id uuid.UUID) error
}

// Service lleva la migración completa de un repositorio de otro sistema.
type Service struct {
	Pool      *pgxpool.Pool
	Q         *store.Queries
	Authz     *authz.Authorizer
	Code      CodeImporter
	Labels    *labels.Service
	Issues    *issues.Service
	Releases  *releases.Service
	IssueMgr  *issueimport.Manager
	Mirror    Mirror
	MasterKey []byte // 32 bytes: con ella se cifra el token del origen mientras la migración lo necesita
	// Enqueue pone en la cola River el trabajo de una migración, dentro de la misma transacción que su fila.
	Enqueue func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
	// EnqueueAccount es lo mismo para el trabajo que lleva una tanda (cuenta.go).
	EnqueueAccount func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
	// Wiki y WikiSource guardan y traen la wiki del repositorio (wiki.go); sin ellos esa pieza no trae nada.
	Wiki       *wiki.Service
	WikiSource WikiSource
	// Space dice cuánto le queda al dueño antes de empezar una tanda; nil: sin tope.
	Space onboarding.Space
	// Bases son las direcciones de la API de cada origen, solo para pruebas (vacío: la pública).
	Bases map[string]string
	// Policy dice qué direcciones de servidor propio se aceptan (la misma de onboarding).
	Policy onboarding.Policy
	Now    func() time.Time
	Off    bool // JIGHUB_MIGRATE=off (interruptor.go)

	starting sync.Map      // quién está pidiendo una ahora mismo
	TurnWait time.Duration // lo que se espera el turno antes de volver a la cola; 0 = un minuto
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func invalid(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindInvalid, Msg: fmt.Sprintf(format, a...)}
}

func conflict(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindConflict, Msg: fmt.Sprintf(format, a...)}
}

func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ---- token ----

func (s *Service) seal(id uuid.UUID, token string) ([]byte, error) {
	if len(s.MasterKey) != 32 {
		return nil, errors.New("falta la clave maestra (JIGHUB_SECRET_KEY)")
	}
	return secretbox.Seal(s.MasterKey, "migracion:"+id.String(), []byte(token))
}

func (s *Service) open(id uuid.UUID, sealed []byte) (string, error) {
	b, err := secretbox.Open(s.MasterKey, "migracion:"+id.String(), sealed)
	return string(b), err
}

func cleanToken(t string) (string, error) {
	t = strings.TrimSpace(t)
	if len(t) > 4096 || strings.ContainsAny(t, "\r\n\x00 \t") {
		return "", invalid("El token tiene espacios o saltos de línea: pégalo tal cual lo dio el servicio de origen.")
	}
	return t, nil
}

// ---- pedir una migración ----

// Target es el destino de una migración.
const (
	TargetNew      = "new"      // proyecto nuevo: el código entra con su historia
	TargetExisting = "existing" // proyecto que ya existe en jighub: se migra lo demás
)

// StartRequest es lo que pide el asistente.
type StartRequest struct {
	Provider string // «github»
	Repo     string // dueño/repo o su dirección
	// Server es la dirección de una instalación propia del origen (GitLab); vacío es el servicio público.
	Server string
	Token  string // opcional; solo se usa para esta migración
	Org    store.Organization
	Target string
	// Project es el destino cuando Target es TargetExisting.
	Project *store.Project
	// Para un proyecto nuevo:
	Name        string
	Description string
	Visibility  string
	Branch      string
	// Pieces son las piezas elegidas (ver Pieces). Para un proyecto nuevo el código va siempre.
	Pieces        []string
	IncludeClosed bool // issues cerrados también
}

// normPieces valida las piezas y las deja en el orden en que corren, sin repetir.
func normPieces(in []string, target string) ([]string, error) {
	want := map[string]bool{}
	for _, p := range in {
		if !ValidPiece(p) {
			return nil, invalid("«%s» no es una pieza que se pueda migrar.", p)
		}
		want[p] = true
	}
	if target == TargetNew {
		want[PieceCode] = true
	} else {
		delete(want, PieceCode)
	}
	var out []string
	for _, p := range Pieces {
		if want[p] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, invalid("Elige al menos una pieza que migrar.")
	}
	return out, nil
}

// Start valida el encargo, comprueba que el origen existe y se puede leer, deja la migración en la cola y devuelve su ficha. Para un
// proyecto nuevo encarga también la importación del código con historia (onboarding), y la migración sigue cuando esa termina.
func (s *Service) Start(ctx context.Context, c accounts.Caller, in StartRequest) (store.Migration, error) {
	if s.Off {
		return store.Migration{}, forbidden(Soon)
	}
	if authz.DiskFull() {
		return store.Migration{}, forbidden(authz.DiskFullMessage)
	}
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() {
		return store.Migration{}, forbidden("Migrar un repositorio lo hace una persona con sesión.")
	}
	if s.Enqueue == nil {
		return store.Migration{}, errors.New("la cola de trabajos no está conectada")
	}
	release, err := s.claim(ctx, c.Actor.ID)
	if err != nil {
		return store.Migration{}, err
	}
	defer release()
	if in.Target != TargetNew && in.Target != TargetExisting {
		return store.Migration{}, invalid("Elige si migras a un proyecto nuevo o a uno que ya existe.")
	}
	pieces, err := normPieces(in.Pieces, in.Target)
	if err != nil {
		return store.Migration{}, err
	}
	token, err := cleanToken(in.Token)
	if err != nil {
		return store.Migration{}, err
	}
	repo := in.Repo
	if strings.TrimSpace(in.Server) != "" {
		q, ok := qualifiers[in.Provider]
		if !ok {
			return store.Migration{}, invalid("Ese origen no admite un servidor propio.")
		}
		if repo, err = q(in.Server, in.Repo); err != nil {
			return store.Migration{}, invalid("%s", err.Error())
		}
	}
	prov, err := s.openProvider(in.Provider, repo, token)
	if err != nil {
		var pe *PermanentError
		if errors.As(err, &pe) {
			return store.Migration{}, invalid("%s", pe.Msg)
		}
		return store.Migration{}, err
	}
	if err := s.checkServer(ctx, prov); err != nil {
		return store.Migration{}, err
	}
	m := store.CreateMigrationParams{ID: uuid.New(), OrgID: in.Org.ID, Provider: in.Provider, Source: prov.Source(), Repo: repoText(prov), Pieces: pieces,
		IncludeClosed: in.IncludeClosed, Target: in.Target, Visibility: in.Visibility, Branch: strings.TrimSpace(in.Branch)}
	by := c.Actor.ID
	m.RequestedBy = &by
	switch in.Target {
	case TargetExisting:
		p := in.Project
		if p == nil || p.OrgID != in.Org.ID {
			return store.Migration{}, invalid("Elige el proyecto al que migrar.")
		}
		if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(*p)) {
			return store.Migration{}, forbidden("Migrar a «" + p.Slug + "» pide poder cambiar sus ajustes.")
		}
		if p.ArchivedAt.Valid {
			return store.Migration{}, conflict("El proyecto está archivado: reábrelo para migrarle cosas.")
		}
		m.ProjectID, m.Slug, m.Name, m.Description, m.Visibility = &p.ID, p.Slug, p.Name, p.Description, p.Visibility
	default:
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = lastSegment(prov.Source())
		}
		if m.Slug, err = onboarding.ValidateName(name); err != nil {
			return store.Migration{}, err
		}
		m.Name, m.Description = m.Slug, strings.TrimSpace(in.Description)
		if !s.Authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(in.Org.ID)) {
			return store.Migration{}, forbidden("Crear proyectos en " + in.Org.Name + " pide ser mantenedor de la organización.")
		}
	}
	// El origen tiene que existir y poder leerse antes de encolar nada: así un token malo se dice aquí y no minutos después.
	if _, err := prov.Describe(ctx); err != nil {
		return store.Migration{}, startFailure(err)
	}
	if token != "" {
		if m.TokenSealed, err = s.seal(m.ID, token); err != nil {
			return store.Migration{}, err
		}
		m.TokenExpiresAt = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	if in.Target == TargetNew {
		imp, err := s.Code.StartImport(ctx, c, onboarding.ImportRequest{Org: in.Org, URL: prov.CloneURL(), Name: m.Slug, Description: m.Description,
			Visibility: in.Visibility, Branch: m.Branch, History: true, Token: token})
		if err != nil {
			return store.Migration{}, err
		}
		m.ImportID = &imp.ID
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return store.Migration{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", in.Org.ID.String()); err != nil {
		return store.Migration{}, err
	}
	q := store.New(tx)
	row, err := q.CreateMigration(ctx, m)
	if isUnique(err) {
		return store.Migration{}, conflict("Ya hay una migración en marcha de ese repositorio a «%s». Espera a que termine.", m.Slug)
	}
	if err != nil {
		return store.Migration{}, err
	}
	for i, p := range pieces {
		if err := q.EnsureMigrationStep(ctx, store.EnsureMigrationStepParams{MigrationID: row.ID, Piece: p, Position: int32(i)}); err != nil {
			return store.Migration{}, err
		}
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &in.Org.ID, Action: ActStarted, ResourceKind: "migration", ResourceID: row.ID.String(), IP: c.IP,
		Detail: map[string]any{"origen": row.Source, "proyecto": in.Org.Slug + "/" + row.Slug, "piezas": pieces, "con_token": token != "", "destino": in.Target}}.By(c.Actor)); err != nil {
		return store.Migration{}, err
	}
	if err := s.Enqueue(ctx, tx, row.ID); err != nil {
		return store.Migration{}, fmt.Errorf("no se pudo poner la migración en la cola: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.Migration{}, err
	}
	return row, nil
}

// openProvider arma el origen. El de una instalación propia lo escribe quien migra: salvo que la política admita la red interna, solo
// conecta con direcciones públicas, comprobadas al conectar (checkServer es el aviso temprano). Con una base puesta por la
// instalación (Bases) no hace falta.
func (s *Service) openProvider(name, repo, token string) (Provider, error) {
	p, err := Open(name, repo, token, s.Bases[name])
	if g, ok := p.(interface{ BlockPrivate() }); err == nil && ok && s.Bases[name] == "" && !s.Policy.AllowPrivate {
		g.BlockPrivate()
	}
	// Las descargas de adjuntos se redirigen a donde diga el origen: a la red interna solo si la instalación la admite.
	if g, ok := p.(interface{ AllowPrivateRedirects() }); err == nil && ok && s.Policy.AllowPrivate {
		g.AllowPrivateRedirects()
	}
	return p, err
}

// checkServer aplica la política de direcciones de onboarding (https y nada de redes internas) al servidor propio de un origen: lo
// conecta el servidor de jighub, así que un servidor cualquiera lo volvería un puente hacia la red interna. El servicio público no se mira.
func (s *Service) checkServer(ctx context.Context, p Provider) error {
	cs, ok := p.(CustomServer)
	if !ok || cs.ServerURL() == "" {
		return nil
	}
	_, err := s.Policy.Check(ctx, p.CloneURL())
	return err
}

func repoText(p Provider) string {
	if rr, ok := p.(RepoRefer); ok {
		return rr.RepoRef()
	}
	return strings.TrimPrefix(p.Source(), p.Name()+".com/")
}

func lastSegment(source string) string {
	if i := strings.LastIndex(source, "/"); i >= 0 {
		return source[i+1:]
	}
	return source
}

// startFailure traduce el fallo de comprobar el origen a algo que se le puede mostrar a la persona.
func startFailure(err error) error {
	var we *WaitError
	var pe *PermanentError
	switch {
	case errors.As(err, &we):
		return conflict("%s", we.Message)
	case errors.As(err, &pe):
		return invalid("%s", pe.Msg)
	}
	return fmt.Errorf("no se pudo comprobar el repositorio de origen: %w", err)
}

// ---- ver, cancelar, reanudar ----

// CanSee dice si esta cuenta puede ver y manejar la migración: quien la pidió, y quien puede crear proyectos en la organización.
func (s *Service) CanSee(ctx context.Context, actor authz.Actor, m store.Migration) bool {
	if actor.IsAnonymous() {
		return false
	}
	if m.RequestedBy != nil && *m.RequestedBy == actor.ID {
		return true
	}
	return s.Authz.Can(ctx, actor, authz.OrgProjectCreate, authz.OrgRes(m.OrgID))
}

func (s *Service) loadManaged(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.Migration, error) {
	m, err := s.Q.GetMigration(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.CanSee(ctx, c.Actor, m)) {
		return store.Migration{}, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa migración no existe."}
	}
	return m, err
}

// Get lee una migración si esta cuenta puede verla.
func (s *Service) Get(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.Migration, error) {
	return s.loadManaged(ctx, c, id)
}

// Cancel detiene una migración. Lo ya traído se queda: cada pieza es idempotente, así que se puede volver a migrar después sin duplicar.
func (s *Service) Cancel(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	m, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return err
	}
	if !Live(m.State) {
		return conflict("Esa migración ya terminó.")
	}
	if n, err := s.Q.RequestMigrationCancel(ctx, id); err != nil {
		return err
	} else if n == 0 {
		return conflict("Esa migración ya terminó.")
	}
	if m.ImportID != nil && m.State == StQueued {
		_ = s.Code.Cancel(ctx, c, *m.ImportID) // si ya no se puede cancelar, la importación sigue sola
	}
	// Una migración que espera el límite del origen o a que arranque no mira la bandera hasta despertar: se cierra aquí.
	if m.State != StRunning || s.abandoned(m) {
		s.finish(ctx, m, StCanceled, "Migración cancelada.", "canceled", "")
	}
	return nil
}

// Resume vuelve a encolar una migración que falló, donde se quedó. token es nuevo y opcional: el anterior se borró al fallar.
func (s *Service) Resume(ctx context.Context, c accounts.Caller, id uuid.UUID, token string) (store.Migration, error) {
	if s.Off {
		return store.Migration{}, forbidden(Soon)
	}
	m, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return m, err
	}
	if m.State != StFailed {
		return m, conflict("Solo se reanuda una migración que falló.")
	}
	if m.RequestedBy != nil { // sigue a nombre de quien la pidió
		release, err := s.claim(ctx, *m.RequestedBy)
		if err != nil {
			return m, err
		}
		defer release()
	}
	if s.Enqueue == nil {
		return m, errors.New("la cola de trabajos no está conectada")
	}
	token, err = cleanToken(token)
	if err != nil {
		return m, err
	}
	var sealed []byte
	var expires pgtype.Timestamptz
	if token != "" {
		if sealed, err = s.seal(id, token); err != nil {
			return m, err
		}
		expires = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	if m.ImportID != nil { // el código falló: se reanuda su importación, que sigue donde se quedó
		if imp, err := s.Q.GetImport(ctx, *m.ImportID); err == nil && imp.State == onboarding.StFailed {
			if _, err := s.Code.Resume(ctx, c, imp.ID, token); err != nil {
				return m, err
			}
		}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return m, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", m.OrgID.String()); err != nil {
		return m, err
	}
	q := store.New(tx)
	out, err := q.RequeueMigration(ctx, store.RequeueMigrationParams{ID: id, TokenSealed: sealed, TokenExpiresAt: expires})
	if errors.Is(err, pgx.ErrNoRows) {
		return m, conflict("Esa migración ya no está en estado de reanudar.")
	}
	if err != nil {
		return m, err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &m.OrgID, Action: ActResumed, ResourceKind: "migration", ResourceID: id.String(), IP: c.IP,
		Detail: map[string]any{"con_token_nuevo": token != ""}}.By(c.Actor)); err != nil {
		return m, err
	}
	if err := s.Enqueue(ctx, tx, id); err != nil {
		return m, err
	}
	return out, tx.Commit(ctx)
}

// Sweep borra los tokens vencidos. Lo dispara el reloj de River.
func (s *Service) Sweep(ctx context.Context) {
	if n, err := s.Q.PurgeMigrationTokens(ctx); err != nil {
		slog.Warn("migrar: no se pudieron purgar los tokens", "error", err)
	} else if n > 0 {
		slog.Info("migrar: tokens borrados", "cantidad", n)
	}
	if _, err := s.Q.PurgeAccountImportTokens(ctx); err != nil {
		slog.Warn("traer cuenta: no se pudieron purgar los tokens", "error", err)
	}
	if err := s.Q.DeleteStaleDraftAccountImports(ctx); err != nil {
		slog.Warn("traer cuenta: no se pudieron borrar las listas sin empezar", "error", err)
	}
}

// ---- lo que ve la pantalla ----

// Step es una pieza con su avance, lista para pintar.
type Step struct {
	store.MigrationStep
	Title string
}

// View es una migración con sus piezas y sus notas.
type View struct {
	Migration store.Migration
	Steps     []Step
	Notes     []store.MigrationNote
	NoteCount map[string]int
	Import    *store.ProjectImport
	Log       []LogLine
}

// LogLine es una línea de la bitácora.
type LogLine struct {
	At   time.Time
	Text string
}

// View reúne lo que la pantalla necesita de una migración.
func (s *Service) View(ctx context.Context, m store.Migration) (View, error) {
	v := View{Migration: m, NoteCount: map[string]int{}}
	rows, err := s.Q.ListMigrationSteps(ctx, m.ID)
	if err != nil {
		return v, err
	}
	for _, r := range rows {
		r.Detail, r.Error = motivo.Limpio(r.Detail), motivo.Limpio(r.Error) // lo guardado antes tampoco sale crudo
		v.Steps = append(v.Steps, Step{MigrationStep: r, Title: PieceTitleFor(m.Provider, r.Piece)})
	}
	if v.Notes, err = s.Q.ListMigrationNotes(ctx, store.ListMigrationNotesParams{MigrationID: m.ID, Limit: 200}); err != nil {
		return v, err
	}
	for i := range v.Notes {
		v.Notes[i].Message = motivo.Limpio(v.Notes[i].Message)
	}
	counts, err := s.Q.CountMigrationNotes(ctx, m.ID)
	if err != nil {
		return v, err
	}
	for _, c := range counts {
		v.NoteCount[c.Piece] = int(c.N)
	}
	if m.ImportID != nil {
		if imp, err := s.Q.GetImport(ctx, *m.ImportID); err == nil {
			imp.Detail, imp.Error = motivo.Limpio(imp.Detail), motivo.Limpio(imp.Error)
			v.Import = &imp
		}
	}
	var lines []struct {
		T time.Time `json:"t"`
		X string    `json:"x"`
	}
	_ = json.Unmarshal(m.Log, &lines)
	for i := len(lines) - 1; i >= 0; i-- {
		v.Log = append(v.Log, LogLine{At: lines[i].T, Text: lines[i].X})
	}
	return v, nil
}

// inTx corre f dentro de una transacción con un Queries ligado a ella.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
