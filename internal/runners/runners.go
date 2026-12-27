// Package runners es el registro de runners de jig (P16 de jig, §6.2): las máquinas que verifican proyectos. jighub guarda quién es
// cada uno, de quién es, su clave pública y qué proyectos puede probar; su token sale de eso en cada refresco, así que asignar o
// quitar un proyecto cambia el alcance del siguiente.
//
// Reglas: un runner es de una organización y de una persona. Asignarle o quitarle un proyecto exige ser su dueña y administrar el
// proyecto (authz.ProjectSettings). Revocarlo lo puede su dueña o un dueño de la organización.
package runners

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// Revoker avisa al jigd de que un runner queda revocado (`runner_revoke`). *jigd.Client lo cumple, y también Asker (revocado.go).
type Revoker interface {
	RevokeRunner(ctx context.Context, id, reason string) (jigd.RunnerRevoked, error)
}

// MaxNameLen es el largo máximo del nombre de un runner.
const MaxNameLen = 60

// Service lleva el registro.
type Service struct {
	// Jigd recibe las revocaciones; nil no avisa a nadie.
	Jigd Revoker
	// Probe firma el token con el que se pregunta a jigd por un runner; nil: no se pregunta.
	Probe Signer
	// Issuer es el `iss` de los tokens de los runners, con el que se pregunta a jigd por uno.
	Issuer string

	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer, jd Revoker) *Service {
	return &Service{Jigd: jd, pool: pool, q: store.New(db.Joined{Pool: pool}), az: az}
}

// Los rechazos van en español en Msg (API, jh) y con su traducción para la web.
func refuse(kind accounts.Kind, t idioma.Texto) error {
	return textos.EntregaFFijo(&accounts.Error{Kind: kind, Msg: t.En(idioma.ES)}, t)
}
func invalid(t idioma.Texto) error   { return refuse(accounts.KindInvalid, t) }
func forbidden(t idioma.Texto) error { return refuse(accounts.KindForbidden, t) }
func notFound() error                { return refuse(accounts.KindNotFound, textos.EntregaFRunnerNoExiste) }

// Person dice si quien pide es una persona con sesión web: lo único que registra, asigna o revoca.
func Person(c accounts.Caller) error {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() || c.Actor.Token != nil {
		return forbidden(textos.EntregaFRunnerPersona)
	}
	return nil
}

// Administered son los proyectos que la persona puede dar a un runner: los que administra y jigd admite por nombre.
func (s *Service) Administered(ctx context.Context, actor authz.Actor) ([]store.Project, error) {
	all, err := s.az.VisibleProjects(ctx, actor)
	if err != nil {
		return nil, err
	}
	var out []store.Project
	for _, p := range all {
		if scope.ValidProject(p.JigdProject) && p.JigdUnlinkedName == nil && s.az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			out = append(out, p)
		}
	}
	return out, nil
}

// Pick comprueba la selección de proyectos de un runner nuevo: al menos uno, todos administrados por la persona y todos de la misma
// organización (la del runner).
func (s *Service) Pick(ctx context.Context, actor authz.Actor, ids []uuid.UUID) (uuid.UUID, []store.Project, error) {
	if len(ids) == 0 {
		return uuid.Nil, nil, invalid(textos.EntregaFRunnerElige)
	}
	mine, err := s.Administered(ctx, actor)
	if err != nil {
		return uuid.Nil, nil, err
	}
	byID := map[uuid.UUID]store.Project{}
	for _, p := range mine {
		byID[p.ID] = p
	}
	var org uuid.UUID
	var out []store.Project
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		p, ok := byID[id]
		if !ok {
			return uuid.Nil, nil, forbidden(textos.EntregaFRunnerSoloAdministrados)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if org != uuid.Nil && org != p.OrgID {
			return uuid.Nil, nil, invalid(textos.EntregaFRunnerUnaOrg)
		}
		org = p.OrgID
		out = append(out, p)
	}
	return org, out, nil
}

// CleanName valida el nombre de un runner.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	if n == 0 || n > MaxNameLen || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", invalid(textos.EntregaFRunnerNombre)
	}
	return name, nil
}

// NewRunner son los datos de un runner que se registra al aprobar su código.
type NewRunner struct {
	Org      uuid.UUID
	Projects []store.Project // salidos de Pick
	Name     string
	JKT      string
	JWK      json.RawMessage
	OS       string
}

// Register crea el runner dentro de la transacción de la aprobación.
func (s *Service) Register(ctx context.Context, q *store.Queries, c accounts.Caller, n NewRunner) (store.Runner, error) {
	var zero store.Runner
	name, err := CleanName(n.Name)
	if err != nil {
		return zero, err
	}
	taken, err := q.RunnerNameTaken(ctx, store.RunnerNameTakenParams{OrgID: n.Org, Name: name})
	if err != nil {
		return zero, err
	}
	if taken {
		return zero, invalid(textos.EntregaFRunnerNombreUsado)
	}
	r, err := q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: n.Org, OwnerUserID: c.Actor.ID, Name: name, Jkt: n.JKT, PublicJwk: n.JWK, MachineOs: n.OS})
	if err != nil {
		return zero, err
	}
	names := make([]string, len(n.Projects))
	for i, p := range n.Projects {
		if _, err := q.AddRunnerProject(ctx, store.AddRunnerProjectParams{RunnerID: r.ID, ProjectID: p.ID, AddedBy: &c.Actor.ID}); err != nil {
			return zero, err
		}
		names[i] = p.Slug
	}
	return r, s.audit(ctx, q, c, r, audit.RunnerRegistered, map[string]any{"nombre": r.Name, "proyectos": names, "clave": r.Jkt})
}

func (s *Service) audit(ctx context.Context, q *store.Queries, c accounts.Caller, r store.Runner, action string, detail map[string]any) error {
	org := r.OrgID
	return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: action, ResourceKind: "runner", ResourceID: r.ID.String(), IP: c.IP, Detail: detail}.By(c.Actor))
}

// Scopes es el alcance del siguiente token de un runner: `project:<nombre>:run` por cada proyecto asignado que su dueña sigue
// administrando. Con la dueña desactivada o el runner revocado devuelve error.
func (s *Service) Scopes(ctx context.Context, r store.Runner) ([]string, error) {
	return tokenScopes(ctx, s.q, s.az, r, uuid.Nil)
}

// SessionScopes es Scopes para quien emite el token de su sesión: fuera quedan además los proyectos de las organizaciones que
// cerraron esa sesión (la quitaron o esperan aprobarla).
func (s *Service) SessionScopes(ctx context.Context, r store.Runner, grant uuid.UUID) ([]string, error) {
	return tokenScopes(ctx, s.q, s.az, r, grant)
}

// tokenScopes es la única decisión sobre qué proyectos entran en el token de un runner: la usan el emisor (Scopes) y Testers.
func tokenScopes(ctx context.Context, q store.Querier, az *authz.Authorizer, r store.Runner, session uuid.UUID) ([]string, error) {
	if r.RevokedAt.Valid {
		return nil, errors.New("el runner está revocado") // idioma: no (lo lee el runner)
	}
	u, err := q.GetUser(ctx, r.OwnerUserID)
	if err != nil {
		return nil, err
	}
	if u.DisabledAt.Valid {
		return nil, errors.New("la cuenta dueña del runner está desactivada") // idioma: no (lo lee el runner)
	}
	projects, err := q.ListRunnerProjects(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	// El runner no es la persona: sin sesión web, solo cuentan sus derechos sobre cada proyecto.
	actor := authz.ActorOf(u)
	closing, err := q.ListCutoffCloses(ctx) // lo que jighub cerró y jig todavía no, fuera
	if err != nil {
		return nil, err
	}
	held, err := q.ListHeldJigdNames(ctx) // y los nombres en duda
	if err != nil {
		return nil, err
	}
	closing = append(closing, held...)
	out := []string{}
	for _, p := range projects {
		if session != uuid.Nil {
			cut, err := az.TokenCut(ctx, actor.WithToken(authz.TokenScope{ID: session}), p.OrgID)
			if err != nil {
				return nil, err
			}
			if cut {
				continue
			}
		}
		res := authz.Resource{Kind: authz.KindProject, OrgID: p.OrgID, ProjectID: p.ID, Visibility: p.Visibility, Held: p.JigdDoubtMs != nil, Closed: p.QuarantinedAt.Valid}
		if scope.ValidProject(p.JigdProject) && p.JigdDoubtMs == nil && p.JigdUnlinkedName == nil && !slices.Contains(closing, p.JigdProject) && az.Can(ctx, actor, authz.ProjectSettings, res) {
			out = append(out, scope.Project(p.JigdProject, scope.Run))
		}
	}
	return out, nil
}

// owned lee un runner vivo de quien pide.
func (s *Service) owned(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.Runner, error) {
	if err := Person(c); err != nil {
		return store.Runner{}, err
	}
	r, err := s.q.GetRunner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (r.OwnerUserID != c.Actor.ID || r.RevokedAt.Valid) {
		return store.Runner{}, notFound()
	}
	return r, err
}

// administeredProject lee un proyecto de la organización del runner que quien pide administra.
func (s *Service) administeredProject(ctx context.Context, c accounts.Caller, r store.Runner, project uuid.UUID) (store.Project, error) {
	p, err := s.q.GetProjectByID(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (p.OrgID != r.OrgID || !s.az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p))) {
		return store.Project{}, invalid(textos.EntregaFRunnerProyectoNoExiste)
	}
	if err != nil {
		return p, err
	}
	if !s.az.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return p, forbidden(textos.EntregaFRunnerPideAdministrar)
	}
	return p, nil
}

// Assign deja que el runner pruebe un proyecto más.
func (s *Service) Assign(ctx context.Context, c accounts.Caller, runner, project uuid.UUID) error {
	r, err := s.owned(ctx, c, runner)
	if err != nil {
		return err
	}
	p, err := s.administeredProject(ctx, c, r, project)
	if err != nil {
		return err
	}
	if p.JigdUnlinkedName != nil {
		return invalid(textos.EntregaFRunnerSinEnlace)
	}
	if !scope.ValidProject(p.JigdProject) {
		return invalid(textos.EntregaFRunnerNombreJig)
	}
	return s.tx(ctx, func(q *store.Queries) error {
		// El cerrojo de acceso y, con él, otra vez: que no hayan sacado a la persona mientras tanto.
		if err := accounts.LockAccess(ctx, q, []uuid.UUID{r.OrgID}, nil, c.Actor.ID); err != nil {
			return err
		}
		if ok, err := accounts.Active(ctx, q, c.Actor.ID); err != nil {
			return err
		} else if !ok {
			return forbidden(textos.EntregaFRunnerCuentaDesactivada)
		}
		if cur, err := q.GetRunner(ctx, r.ID); err != nil {
			return err
		} else if cur.RevokedAt.Valid {
			return notFound()
		}
		if !authz.New(q).Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			return forbidden(textos.EntregaFRunnerPideAdministrar)
		}
		n, err := q.AddRunnerProject(ctx, store.AddRunnerProjectParams{RunnerID: r.ID, ProjectID: p.ID, AddedBy: &c.Actor.ID})
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, q, c, r, audit.RunnerProjectAdded, map[string]any{"nombre": r.Name, "proyecto": p.Slug})
	})
}

// Unassign quita un proyecto al runner.
func (s *Service) Unassign(ctx context.Context, c accounts.Caller, runner, project uuid.UUID) error {
	r, err := s.owned(ctx, c, runner)
	if err != nil {
		return err
	}
	p, err := s.administeredProject(ctx, c, r, project)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		if err := accounts.LockAccess(ctx, q, []uuid.UUID{r.OrgID}, nil); err != nil {
			return err
		}
		n, err := q.RemoveRunnerProject(ctx, store.RemoveRunnerProjectParams{RunnerID: r.ID, ProjectID: p.ID})
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, q, c, r, audit.RunnerProjectRemoved, map[string]any{"nombre": r.Name, "proyecto": p.Slug})
	})
}

// Notice dice si jigd quedó avisado de una revocación.
type Notice string

const (
	NoticeSent        Notice = "avisado"
	NoticeUnsupported Notice = "jigd todavía no admite el aviso" // idioma: no (valor, no se enseña)
	NoticeFailed      Notice = "jigd no respondió"               // idioma: no (valor, no se enseña)
)

// Revoke deja de renovar los tokens del runner y avisa a jigd.
func (s *Service) Revoke(ctx context.Context, c accounts.Caller, runner uuid.UUID) (store.Runner, Notice, error) {
	var none store.Runner
	if err := Person(c); err != nil {
		return none, "", err
	}
	r, err := s.q.GetRunner(ctx, runner)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, "", notFound()
	}
	if err != nil {
		return none, "", err
	}
	if r.OwnerUserID != c.Actor.ID && !s.az.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(r.OrgID)) {
		return none, "", notFound()
	}
	if r.RevokedAt.Valid {
		return r, "", invalid(textos.EntregaFRunnerYaRevocado)
	}
	reason := "revocado en jighub por @" + c.Actor.Handle // idioma: no (se guarda)
	err = s.tx(ctx, func(q *store.Queries) error {
		n, err := q.RevokeRunner(ctx, store.RevokeRunnerParams{ID: r.ID, RevokedBy: &c.Actor.ID, RevokedReason: reason})
		if err != nil {
			return err
		}
		if n == 0 {
			return invalid(textos.EntregaFRunnerYaRevocado)
		}
		if err := q.RevokeRunnerGrants(ctx, store.RevokeRunnerGrantsParams{RunnerID: &r.ID, RevokedBy: &c.Actor.ID, RevokedReason: reason}); err != nil {
			return err
		}
		return s.audit(ctx, q, c, r, audit.RunnerRevoked, map[string]any{"nombre": r.Name})
	})
	if err != nil {
		return r, "", err
	}
	return r, s.Notify(ctx, r.ID, reason), nil
}

// Notify avisa a jigd de una revocación ya hecha. Un fallo no la deshace: sin refresco, el token caduca solo.
func (s *Service) Notify(ctx context.Context, runner uuid.UUID, reason string) Notice {
	if s.Jigd == nil {
		return NoticeUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.Jigd.RevokeRunner(ctx, tokens.RunnerSubject(runner), reason)
	var je *jigd.Error
	switch {
	case err == nil:
		return NoticeSent
	case errors.As(err, &je) && je.Code == jigd.CodeOutdated:
		return NoticeUnsupported
	}
	slog.Warn("runners: jigd no recibió la revocación", "runner", runner, "error", err)
	return NoticeFailed
}

func (s *Service) tx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
