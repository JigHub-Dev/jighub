package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/releases"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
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

// Service trae a un proyecto lo que un repositorio de otro sistema tiene además del código.
type Service struct {
	Pool      *pgxpool.Pool
	Q         *store.Queries
	Authz     *authz.Authorizer
	Labels    *labels.Service
	Issues    *issues.Service
	Proposals *proposals.Service // nil: los pull requests abiertos no se traen
	Releases  *releases.Service
	Wiki      *wiki.Service // nil: la pieza de la wiki no se trae
	IssueMgr  *issueimport.Manager
	Mirror    Mirror
	MasterKey []byte // 32 bytes: con ella se cifra el token del origen mientras la migración lo necesita
	// Enqueue pone en la cola River el trabajo de una migración, dentro de la misma transacción que su fila.
	Enqueue func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
	// BaseURL es la dirección de este jighub: las notas de una versión enlazan con ella lo que se copia (copiar.go).
	BaseURL string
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

// conFrase es invalid o conflict con la frase en los dos idiomas; Msg sigue en español.
func conFrase(f textos.EntregaAFrase, fail func(string, ...any) error) error {
	return textos.EntregaFCon(fail("%s", f.ES()), f)
}

func conflict(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindConflict, Msg: fmt.Sprintf(format, a...)}
}

func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }

// ---- token ----

func (s *Service) seal(id uuid.UUID, token string) ([]byte, error) {
	if len(s.MasterKey) != 32 {
		return nil, errors.New("falta la clave maestra (JIGHUB_SECRET_KEY)") // idioma: no, error del servidor
	}
	return secretbox.Seal(s.MasterKey, "migracion:"+id.String(), []byte(token))
}

func (s *Service) open(id uuid.UUID, sealed []byte) (string, error) {
	b, err := secretbox.Open(s.MasterKey, "migracion:"+id.String(), sealed)
	return string(b), err
}

func cleanToken(t string) (string, error) {
	t, ok := secretbox.CleanToken(t)
	if !ok {
		return "", textos.EntregaFFijo(invalid("%s", textos.EntregaFMigTokenEspacios.En(idioma.ES)), textos.EntregaFMigTokenEspacios)
	}
	return t, nil
}

// ---- pedir una migración ----

// El destino de una migración es siempre un proyecto que ya existe.
const (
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
	// Project es el proyecto de destino.
	Project *store.Project
	// Pieces son las piezas elegidas (ver Pieces).
	Pieces        []string
	IncludeClosed bool // issues cerrados también
}

// normPieces valida las piezas y las deja en el orden en que corren, sin repetir.
func normPieces(in []string) ([]string, error) {
	want := map[string]bool{}
	for _, p := range in {
		if !ValidPiece(p) {
			return nil, conFrase(func(ctx context.Context) string { return textos.EntregaFMigPiezaNoValida.T(ctx, p) }, invalid)
		}
		want[p] = true
	}
	var out []string
	for _, p := range Pieces {
		if want[p] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, textos.EntregaFFijo(invalid("%s", textos.EntregaFMigEligePieza.En(idioma.ES)), textos.EntregaFMigEligePieza)
	}
	return out, nil
}

// Start valida el encargo, comprueba que el origen existe y se puede leer, deja la migración en la cola y devuelve su ficha.
func (s *Service) Start(ctx context.Context, c accounts.Caller, in StartRequest) (store.Migration, error) {
	if s.Off {
		return store.Migration{}, textos.EntregaFFijo(forbidden(Soon), textos.EntregaFMigPronto)
	}
	if authz.DiskFull() {
		return store.Migration{}, forbidden(authz.DiskFullMessage)
	}
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() {
		return store.Migration{}, textos.EntregaFFijo(forbidden(textos.EntregaFMigPersona.En(idioma.ES)), textos.EntregaFMigPersona)
	}
	if s.Enqueue == nil {
		return store.Migration{}, errors.New("la cola de trabajos no está conectada") // idioma: no, error interno
	}
	release, err := s.claim(ctx, c.Actor.ID)
	if err != nil {
		return store.Migration{}, err
	}
	defer release()
	pieces, err := normPieces(in.Pieces)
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
			return store.Migration{}, textos.EntregaFFijo(invalid("%s", textos.EntregaFMigSinServidor.En(idioma.ES)), textos.EntregaFMigSinServidor)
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
		IncludeClosed: in.IncludeClosed, Target: TargetExisting}
	by := c.Actor.ID
	m.RequestedBy = &by
	p := in.Project
	if p == nil || p.OrgID != in.Org.ID {
		return store.Migration{}, textos.EntregaFFijo(invalid("%s", textos.EntregaFMigEligeProyecto.En(idioma.ES)), textos.EntregaFMigEligeProyecto)
	}
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(*p)) {
		return store.Migration{}, textos.EntregaFCon(forbidden(textos.EntregaFMigPideAjustes.T(textos.EntregaAES(), p.Slug)), func(ctx context.Context) string {
			return textos.EntregaFMigPideAjustes.T(ctx, p.Slug)
		})
	}
	if p.ArchivedAt.Valid {
		return store.Migration{}, textos.EntregaFFijo(conflict("%s", textos.EntregaFMigArchivado.En(idioma.ES)), textos.EntregaFMigArchivado)
	}
	m.ProjectID, m.Slug, m.Name, m.Description, m.Visibility = &p.ID, p.Slug, p.Name, p.Description, p.Visibility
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
	if store.IsUnique(err) {
		return store.Migration{}, conFrase(func(ctx context.Context) string { return textos.EntregaFMigEnMarcha.T(ctx, m.Slug) }, conflict)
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
		Detail: map[string]any{"origen": row.Source, "proyecto": in.Org.Slug + "/" + row.Slug, "piezas": pieces, "con_token": token != ""}}.By(c.Actor)); err != nil {
		return store.Migration{}, err
	}
	if err := s.Enqueue(ctx, tx, row.ID); err != nil {
		return store.Migration{}, fmt.Errorf("no se pudo poner la migración en la cola: %w", err) // idioma: no, error interno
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
	var dns *net.DNSError
	if errors.As(err, &dns) {
		origin := "Gitea/Forgejo"
		if p.Name() == "gitlab" {
			origin = "GitLab"
		}
		return conFrase(func(ctx context.Context) string { return textos.IssuesIImpSinServidor.T(ctx, origin) }, invalid)
	}
	return err
}

func repoText(p Provider) string {
	if rr, ok := p.(RepoRefer); ok {
		return rr.RepoRef()
	}
	return strings.TrimPrefix(p.Source(), p.Name()+".com/")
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
	// Lo que contestó el origen, o que no se pudo hablar con él, se le dice a la persona: no es un fallo de jighub.
	var said interface{ Mensaje(context.Context) string }
	if errors.As(err, &said) {
		return textos.EntregaFCon(conflict("%s", issueimport.Reason(err)), said.Mensaje)
	}
	return fmt.Errorf("no se pudo comprobar el repositorio de origen: %w", err) // idioma: no, error interno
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
		return store.Migration{}, textos.EntregaFFijo(&accounts.Error{Kind: accounts.KindNotFound, Msg: textos.EntregaFMigNoExiste.En(idioma.ES)}, textos.EntregaFMigNoExiste)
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
		return textos.EntregaFFijo(conflict("%s", textos.EntregaFMigTerminada.En(idioma.ES)), textos.EntregaFMigTerminada)
	}
	if n, err := s.Q.RequestMigrationCancel(ctx, id); err != nil {
		return err
	} else if n == 0 {
		return textos.EntregaFFijo(conflict("%s", textos.EntregaFMigTerminada.En(idioma.ES)), textos.EntregaFMigTerminada)
	}
	// Una migración que espera el límite del origen o a que arranque no mira la bandera hasta despertar: se cierra aquí.
	if m.State != StRunning || s.abandoned(m) {
		s.finish(ctx, m, StCanceled, "Migración cancelada.", "canceled", "") // idioma: no (se guarda en la migración)
	}
	return nil
}

// Resume vuelve a encolar una migración que falló, donde se quedó. token es nuevo y opcional: el anterior se borró al fallar.
func (s *Service) Resume(ctx context.Context, c accounts.Caller, id uuid.UUID, token string) (store.Migration, error) {
	if s.Off {
		return store.Migration{}, textos.EntregaFFijo(forbidden(Soon), textos.EntregaFMigPronto)
	}
	m, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return m, err
	}
	if m.State != StFailed {
		return m, textos.EntregaFFijo(conflict("%s", textos.EntregaFMigSoloFallida.En(idioma.ES)), textos.EntregaFMigSoloFallida)
	}
	if m.RequestedBy != nil { // sigue a nombre de quien la pidió
		release, err := s.claim(ctx, *m.RequestedBy)
		if err != nil {
			return m, err
		}
		defer release()
	}
	if s.Enqueue == nil {
		return m, errors.New("la cola de trabajos no está conectada") // idioma: no, error interno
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
		return m, textos.EntregaFFijo(conflict("%s", textos.EntregaFMigNoReanudable.En(idioma.ES)), textos.EntregaFMigNoReanudable)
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
		v.Steps = append(v.Steps, Step{MigrationStep: r, Title: PieceTitleForIn(ctx, m.Provider, r.Piece)})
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
