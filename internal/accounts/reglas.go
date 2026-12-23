package accounts

// Reglas de organización: el mínimo que una organización pide a todos sus proyectos y lo que un proyecto endurece
// (docs/diseno/reglas-de-organizacion.md). Aquí se cambian y se lee lo que no cumple. Las hacen cumplir la base (visibilidad),
// internal/jigd y el emisor de tokens (revisión), authz y la emisión de tokens (días).

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// MaxRuleTokenDays es el tope de días más largo que se puede fijar: la vida máxima de un token.
const MaxRuleTokenDays = 90

// errAboveRule lo dice la base (jighub_regla_de_visibilidad): la regla vive allí.
var errAboveRule = campoerr.Con(invalid("La organización no admite esa visibilidad en sus proyectos (Organización, Reglas)."), campoerr.Dato{Field: "visibility", Expected: "una que admita la organización"})

func visibilityRank(v string) int {
	switch v {
	case authz.VisPublic:
		return 2
	case authz.VisInternal:
		return 1
	}
	return 0
}

// VisibilityAllowed dice si bajo esas reglas un proyecto puede quedar con esa visibilidad.
func VisibilityAllowed(r store.OrgRule, visibility string) bool {
	return r.MaxVisibility == "" || visibilityRank(visibility) <= visibilityRank(r.MaxVisibility)
}

// RulesOfOrg son las reglas de una organización; sin fila, ninguna.
func RulesOfOrg(ctx context.Context, q store.Querier, org uuid.UUID) (store.OrgRule, error) {
	r, err := q.GetOrgRules(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.OrgRule{OrgID: org, MaxVisibility: authz.VisPublic}, nil
	}
	return r, err
}

// RulesOfProject es lo que endurece un proyecto; sin fila, nada.
func RulesOfProject(ctx context.Context, q store.Querier, project uuid.UUID) (store.ProjectRule, error) {
	r, err := q.GetProjectRules(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProjectRule{ProjectID: project}, nil
	}
	return r, err
}

// CheckVisibilityRule rechaza una visibilidad que la organización no admite. La usan las altas antes de escribir nada en jig.
func CheckVisibilityRule(ctx context.Context, q store.Querier, org uuid.UUID, visibility string) error {
	if err := CheckInstanceVisibility(ctx, q, visibility); err != nil {
		return err
	}
	r, err := RulesOfOrg(ctx, q, org)
	if err != nil {
		return err
	}
	if !VisibilityAllowed(r, visibility) {
		return errAboveRule
	}
	return nil
}

// ReviewRequired dice si alguna fila de jighub sobre ese proyecto de jig exige revisión.
func ReviewRequired(ctx context.Context, q store.Querier, jigdProject string) (bool, error) {
	held, err := q.ListJigProjectsRequiringReview(rls.Maintenance(ctx, "revisión exigida: alguna fila de ese proyecto de jig la pide"), []string{jigdProject})
	return len(held) > 0, err
}

// OrgRulesInput es lo que se fija en una organización. MaxTokenDays 0 es sin tope.
type OrgRulesInput struct {
	MaxVisibility string
	RequireReview bool
	MaxTokenDays  int
	// ForbidPushMirror: ningún proyecto envía su código a un repositorio externo (docs/diseno/ESPEJO-SALIENTE.md).
	ForbidPushMirror bool
	// Review son los vistos buenos que la organización pide en todos sus proyectos (reglas_vistos.go); nil los deja como estén.
	Review *ReviewFloor
}

// ProjectRulesInput es lo que endurece un proyecto.
type ProjectRulesInput struct {
	RequireReview bool
	MaxTokenDays  int
}

func ruleDays(days int) (*int32, error) {
	if days == 0 {
		return nil, nil
	}
	if days < 1 || days > MaxRuleTokenDays {
		return nil, invalid("La caducidad máxima va de 1 a %d días, o vacía para no poner tope.", MaxRuleTokenDays)
	}
	n := int32(days)
	return &n, nil
}

// personOnly: una regla la cambia una persona con su sesión, nunca un token.
func personOnly(c Caller) error {
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return forbidden("Las reglas se cambian con tu sesión en la web, no con un token.")
	}
	return nil
}

func orgRuleDetail(r store.OrgRule) map[string]any {
	days := 0
	if r.MaxTokenDays != nil {
		days = int(*r.MaxTokenDays)
	}
	return map[string]any{"visibilidad_máxima": r.MaxVisibility, "revisión": r.RequireReview, "días_de_token": days}
}

func projectRuleDetail(r store.ProjectRule) map[string]any {
	days := 0
	if r.MaxTokenDays != nil {
		days = int(*r.MaxTokenDays)
	}
	return map[string]any{"revisión": r.RequireReview, "días_de_token": days}
}

// SetOrgRules fija las reglas. Solo dueños. No cambia ningún proyecto ni credencial que ya exista.
func (s *Service) SetOrgRules(ctx context.Context, c Caller, org store.Organization, in OrgRulesInput) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgSettings, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	if err := checkVisibility(in.MaxVisibility); err != nil {
		return err
	}
	days, err := ruleDays(in.MaxTokenDays)
	if err != nil {
		return err
	}
	if f := in.Review; f != nil && (f.MinApprovals < 0 || f.MinApprovals > MaxOrgApprovals) {
		return &Error{Kind: KindInvalid, Msg: "Los vistos buenos de la organización van de 0 (no pedir) a 6."}
	}
	can := s.allowed(c, authz.OrgSettings, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org.ID); err != nil { // nadie abre un proyecto mientras tanto
			return err
		}
		before, err := RulesOfOrg(ctx, q, org.ID)
		if err != nil {
			return err
		}
		by := c.Actor.ID
		after, err := q.UpsertOrgRules(ctx, store.UpsertOrgRulesParams{OrgID: org.ID, MaxVisibility: in.MaxVisibility, RequireReview: in.RequireReview, MaxTokenDays: days, UpdatedBy: &by})
		if err != nil {
			return err
		}
		detail := map[string]any{"antes": orgRuleDetail(before), "después": orgRuleDetail(after), "envío_externo_prohibido": in.ForbidPushMirror}
		if in.Review != nil {
			was, err := s.ReviewFloor(ctx, org.ID)
			if err != nil {
				return err
			}
			if err := s.saveReviewFloor(ctx, org.ID, *in.Review); err != nil {
				return err
			}
			detail["vistos_buenos"] = map[string]any{"antes": was.MinApprovals, "después": in.Review.MinApprovals,
				"caducan_antes": was.DismissOnPush, "caducan_después": in.Review.DismissOnPush,
				"resueltas_antes": was.RequireResolved, "resueltas_después": in.Review.RequireResolved}
		}
		if err := q.SetOrgForbidPushMirror(ctx, store.SetOrgForbidPushMirrorParams{ID: org.ID, ForbidPushMirror: in.ForbidPushMirror}); err != nil {
			return err
		}
		if in.ForbidPushMirror {
			if err := q.PauseOrgPushMirrors(ctx, org.ID); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgRulesChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
}

// SetProjectRules fija lo que el proyecto pide de más. Solo dueños del proyecto; nunca relaja lo de la organización.
func (s *Service) SetProjectRules(ctx context.Context, c Caller, p store.Project, in ProjectRulesInput) error {
	res := authz.ProjectRes(p)
	if err := s.must(ctx, c, authz.ProjectAccess, res, &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	days, err := ruleDays(in.MaxTokenDays)
	if err != nil {
		return err
	}
	can := s.allowed(c, authz.ProjectAccess, res, p.OrgID, "project", p.Slug)
	return s.locked(ctx, p.OrgID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, p.OrgID); err != nil { // contra un cambio de las de la organización
			return err
		}
		org, err := RulesOfOrg(ctx, q, p.OrgID)
		if err != nil {
			return err
		}
		if days != nil && org.MaxTokenDays != nil && *days > *org.MaxTokenDays {
			return invalid("La organización ya pide tokens de %d días como mucho: el proyecto solo puede pedir menos.", *org.MaxTokenDays)
		}
		before, err := RulesOfProject(ctx, q, p.ID)
		if err != nil {
			return err
		}
		review := in.RequireReview
		if org.RequireReview { // la casilla llega apagada porque no se puede tocar: se conserva lo que el proyecto había elegido
			review = review || before.RequireReview
		}
		by := c.Actor.ID
		after, err := q.UpsertProjectRules(ctx, store.UpsertProjectRulesParams{ProjectID: p.ID, RequireReview: review, MaxTokenDays: days, UpdatedBy: &by})
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRulesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"antes": projectRuleDetail(before), "después": projectRuleDetail(after)}}.By(c.Actor))
	})
}

// CutResult es lo que hizo «Revocar»: lo que se revocó del todo. Lo demás que no cumplía dejó de servir en la organización.
type CutResult struct{ Tokens, Grants, Scim int }

const cutReason = "no cumplía la caducidad máxima de la organización"

var errNoTokenRule = invalid("No hay tope de días puesto: no hay nada que revocar.")

// CutOrgTokens revoca las credenciales que no cumplen el tope de días. Solo dueños. Lo que solo sirve en la organización se
// revoca del todo; lo que también sirve fuera deja de servir aquí y sigue igual en lo demás.
func (s *Service) CutOrgTokens(ctx context.Context, c Caller, org store.Organization) (res CutResult, err error) {
	on := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgSettings, on, &org.ID, "org", org.Slug); err != nil {
		return res, err
	}
	if err := personOnly(c); err != nil {
		return res, err
	}
	can := s.allowed(c, authz.OrgSettings, on, org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		rules, err := RulesOfOrg(ctx, q, org.ID)
		if err != nil {
			return err
		}
		if rules.MaxTokenDays == nil {
			return errNoTokenRule
		}
		tokens, err := q.RevokeTokensOnlyOfOrg(ctx, store.RevokeTokensOnlyOfOrgParams{OrgID: org.ID, Revoker: c.Actor.ID})
		if err != nil {
			return err
		}
		for _, t := range tokens {
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TokenRevoked, ResourceKind: "token", ResourceID: t.ID.String(), IP: c.IP,
				Detail: map[string]any{"titular": t.Handle, "prefijo": t.Prefix, "motivo": cutReason}}.By(c.Actor)); err != nil {
				return err
			}
		}
		grants, err := q.RevokeGrantsOnlyOfOrg(ctx, store.RevokeGrantsOnlyOfOrgParams{OrgID: org.ID, Revoker: c.Actor.ID, Reason: cutReason})
		if err != nil {
			return err
		}
		if len(grants) > 0 {
			if err := q.CortarTokensDeAutorizaciones(ctx, grants); err != nil {
				return err
			}
		}
		for _, id := range grants {
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OAuthGrantRevoked, ResourceKind: "oauth_grant", ResourceID: id.String(), IP: c.IP,
				Detail: map[string]any{"motivo": cutReason}}.By(c.Actor)); err != nil {
				return err
			}
		}
		scim, err := q.RevokeScimTokensOverOrgRule(ctx, store.RevokeScimTokensOverOrgRuleParams{OrgID: org.ID, Revoker: c.Actor.ID})
		if err != nil {
			return err
		}
		for _, id := range scim {
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ScimTokenRevoked, ResourceKind: "scim_token", ResourceID: id.String(), IP: c.IP,
				Detail: map[string]any{"motivo": cutReason}}.By(c.Actor)); err != nil {
				return err
			}
		}
		if err := q.CutOrgTokens(ctx, org.ID); err != nil {
			return err
		}
		res = CutResult{Tokens: len(tokens), Grants: len(grants), Scim: len(scim)}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgTokensCut, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"días_de_token": *rules.MaxTokenDays, "tokens_revocados": res.Tokens, "permisos_revocados": res.Grants, "scim_revocados": res.Scim}}.By(c.Actor))
	})
	return res, err
}

// CutProjectTokens quita el plazo de gracia del tope del proyecto: lo que no lo cumple deja de servir en él. No revoca nada en
// otros sitios.
func (s *Service) CutProjectTokens(ctx context.Context, c Caller, p store.Project) error {
	on := authz.ProjectRes(p)
	if err := s.must(ctx, c, authz.ProjectAccess, on, &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	can := s.allowed(c, authz.ProjectAccess, on, p.OrgID, "project", p.Slug)
	return s.locked(ctx, p.OrgID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		rules, err := RulesOfProject(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if rules.MaxTokenDays == nil {
			return errNoTokenRule
		}
		if err := q.CutProjectTokens(ctx, p.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectTokensCut, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"días_de_token": *rules.MaxTokenDays}}.By(c.Actor))
	})
}

// RuleReport es lo que hoy no cumple las reglas de la organización. Nada de esto se cambia solo.
type RuleReport struct {
	Projects []store.ListProjectsAboveMaxVisibilityRow // más abiertos que el tope
	Reviews  []store.ListStoppedByReviewRow            // derivados: lo que la revisión detiene o detendría
	Tokens   []store.ListTokensOverOrgRuleRow
	Grants   []store.ListGrantsOverOrgRuleRow
	Scim     []store.ListScimTokensOverOrgRuleRow
	// NoStrongAuth son las personas sin segundo paso, con la política de Seguridad encendida.
	NoStrongAuth int
}

// Empty dice si todo cumple.
func (r RuleReport) Empty() bool {
	return len(r.Projects)+len(r.Stopped(true))+len(r.Tokens)+len(r.Grants)+len(r.Scim)+r.NoStrongAuth == 0
}

// Stopped son los proyectos con espejo u original: los que la revisión ya detiene (held) o los que detendría.
func (r RuleReport) Stopped(held bool) (out []store.ListStoppedByReviewRow) {
	for _, p := range r.Reviews {
		if p.Held == held {
			out = append(out, p)
		}
	}
	return out
}

// Pending es cuántas credenciales que no cumplen el tope siguen sirviendo en la organización.
func (r RuleReport) Pending() int {
	n := len(r.Scim)
	if len(r.Tokens) > 0 {
		n += int(r.Tokens[0].Pending)
	}
	if len(r.Grants) > 0 {
		n += int(r.Grants[0].Pending)
	}
	return n
}

// OwnsOrg dice si quien actúa es dueño de la organización; con un token, además, si el token llega a leerla.
func (s *Service) OwnsOrg(ctx context.Context, c Caller, org store.Organization) bool {
	res := authz.OrgRes(org.ID)
	if c.Actor.Token == nil {
		return s.az.Can(ctx, c.Actor, authz.OrgSettings, res)
	}
	if !c.Actor.IsHuman() || !s.az.Can(ctx, c.Actor, authz.OrgRead, res) {
		return false
	}
	role, err := s.az.OrgRole(ctx, c.Actor, org.ID)
	return err == nil && role == authz.RoleOwner
}

// OrgRuleReport lista lo que no cumple. Es de dueños.
func (s *Service) OrgRuleReport(ctx context.Context, c Caller, org store.Organization) (rep RuleReport, err error) {
	if !s.OwnsOrg(ctx, c, org) {
		return rep, s.denied(ctx, c, &org.ID, authz.OrgSettings, "org", org.Slug)
	}
	ctx = rls.WithOrg(ctx, org.ID)
	if rep.Projects, err = s.q.ListProjectsAboveMaxVisibility(ctx, org.ID); err != nil {
		return rep, err
	}
	if rep.Reviews, err = s.q.ListStoppedByReview(ctx, store.ListStoppedByReviewParams{OrgID: org.ID}); err != nil {
		return rep, err
	}
	if rep.Tokens, err = s.q.ListTokensOverOrgRule(ctx, org.ID); err != nil {
		return rep, err
	}
	if rep.Grants, err = s.q.ListGrantsOverOrgRule(ctx, org.ID); err != nil {
		return rep, err
	}
	if rep.Scim, err = s.q.ListScimTokensOverOrgRule(ctx, org.ID); err != nil {
		return rep, err
	}
	cur, err := s.q.GetOrg(ctx, org.ID)
	if err != nil || !cur.RequireStrongAuth {
		return rep, err
	}
	members, err := s.q.ListOrgMembersFactors(ctx, org.ID)
	if err != nil {
		return rep, err
	}
	for _, m := range members {
		if !m.Unaccepted && !m.HasPasskey && !m.HasTotp {
			rep.NoStrongAuth++
		}
	}
	outside, err := s.q.ListOrgOutsideFactors(ctx, org.ID)
	if err != nil {
		return rep, err
	}
	for _, m := range outside {
		if !m.HasPasskey && !m.HasTotp {
			rep.NoStrongAuth++
		}
	}
	return rep, nil
}

// errAboveInstance: el tope de toda la instalación (internal/politica), que la organización no puede saltarse.
var errAboveInstance = campoerr.Con(invalid("Esta instalación no admite proyectos, tableros ni fragmentos con esa visibilidad."), campoerr.Dato{Field: "visibility", Expected: "una que admita la instalación"})

// CheckInstanceVisibility rechaza una visibilidad por encima del tope de la instalación. La base lo aplica igual (deja el valor
// en el tope); esto es para decirlo antes.
func CheckInstanceVisibility(ctx context.Context, q politica.Reader, visibility string) error {
	if visibility == authz.VisPrivate {
		return nil
	}
	most, err := politica.MaxVisibility(ctx, q)
	if err != nil {
		return err
	}
	if !(politica.Limits{MaxVisibility: most}).Allows(visibility) {
		return errAboveInstance
	}
	return nil
}
