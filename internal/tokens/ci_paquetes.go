package tokens

// Publicar paquetes desde CI. npm y curl hablan con jighub, no con jigd, así que el canje con `audience` igual a la dirección
// del registro entrega un token distinto: su audiencia es jighub (jigd no lo admite, y el de jigd no vale en el registro), sus
// alcances son solo de paquetes, proyecto por proyecto, y es Bearer (npm no firma pruebas DPoP). Dura lo que diga la política,
// como mucho 5 minutos, y en cada uso se vuelve a mirar que la política siga valiendo.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/nombres"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxPackageProjects es cuántos proyectos nombra un token del registro: va en una cabecera.
const maxPackageProjects = 50

// RegistryAudience es el `audience` con el que se pide un token para publicar o instalar paquetes.
func (e *Exchanger) RegistryAudience() string { return e.Issuer + "/registry" }

func packageScope(project uuid.UUID, act authz.Action) string {
	return "package:" + project.String() + ":" + strings.TrimPrefix(string(act), "package.")
}

// packageScopes son los alcances de paquetes que el actor tiene hoy en esos proyectos.
func (e *Exchanger) packageScopes(ctx context.Context, actor authz.Actor, projects []store.Project) []string {
	var out []string
	for _, p := range projects {
		if p.JigdDoubtMs != nil {
			continue
		}
		outside := actor.Kind == "agent" && e.Outside != nil && e.Outside(ctx, actor, p.OrgID)
		res := authz.ProjectRes(p)
		if e.az.Can(ctx, actor, authz.PackageRead, res) {
			out = append(out, packageScope(p.ID, authz.PackageRead))
		}
		if !outside && !p.ArchivedAt.Valid && e.az.Can(ctx, actor, authz.PackagePublish, res) {
			out = append(out, packageScope(p.ID, authz.PackagePublish))
		}
	}
	return out
}

// registryToken termina un canje que pidió la audiencia del registro. ts ya trae lo de la política.
func (e *Exchanger) registryToken(ctx context.Context, r ExchangeRequest, pol store.TrustPolicy, agent store.User, owner ciOwner,
	ts authz.TokenScope, backer uuid.UUID, sub string) (ExchangeResponse, *OAuthError) {
	var zero ExchangeResponse
	all, err := e.q.ListProjects(ctx, pol.OrgID)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo calcular el alcance") // idioma: no: lo lee la API
	}
	// Con jighub_project, solo ese aunque la política sea de toda la organización.
	named := strings.ToLower(strings.TrimSpace(r.Project))
	projects := slices.DeleteFunc(all, func(p store.Project) bool {
		return !ts.ProjectIDs[p.ID] || named != "" && !nombres.SameProject(p.Slug, named)
	})
	if len(projects) > maxPackageProjects {
		return zero, oerr(400, "invalid_scope", "di el proyecto con jighub_project: son demasiados para un solo token") // idioma: no: lo lee la API
	}
	var allowed []string
	if len(projects) > 0 {
		allowed = e.packageScopes(ctx, authz.ActorOf(agent).WithToken(ts), projects)
	}
	scopes, err := narrow(allowed, asAllowed(r.Scope, allowed))
	if err != nil || len(scopes) == 0 {
		e.au.Log(ctx, audit.Event{OrgID: &pol.OrgID, Action: audit.CIExchange, ResourceKind: "trust_policy", ResourceID: pol.ID.String(), Result: audit.Denied, IP: r.IP,
			Detail: map[string]any{"politica": pol.Name, "motivo": "sin permiso de paquetes en lo que cubre la política"}}) // idioma: no: lo lee la API
		return zero, oerr(400, "invalid_scope", "la política no da permiso de paquetes aquí") // idioma: no: lo lee la API
	}
	ttl := time.Duration(pol.TtlSeconds) * time.Second
	if ttl < citrust.MinTTL || ttl > citrust.MaxTTL {
		ttl = citrust.DefaultTTL
	}
	now := e.now()
	signed, claims, err := e.keys.Mint(ctx, Claims{
		Iss: e.Issuer, Sub: agent.Handle, UID: agent.ID.String(), Aud: e.RegistryAudience(), ClientID: "ci:" + pol.ID.String(), Scope: strings.Join(scopes, " "),
		Handle: agent.Handle, Kind: "agent", Human: owner.human, Responsible: owner.responsible, Nbf: now.Unix(), Exp: now.Add(ttl).Unix(),
	}, backer, now)
	if err != nil || len(signed) > MaxTokenBytes {
		return zero, oerr(500, "server_error", "no se pudo firmar el token") // idioma: no: lo lee la API
	}
	_ = e.q.TouchTrustPolicy(ctx, pol.ID)
	e.au.Log(ctx, audit.Event{OrgID: &pol.OrgID, ActorID: agent.ID, ActorKind: "agent", Action: audit.CIExchange, ResourceKind: "trust_policy", ResourceID: pol.ID.String(), IP: r.IP,
		Detail: map[string]any{"politica": pol.Name, "sub": sub, "aud": claims.Aud, "alcances": len(scopes), "vence": time.Unix(claims.Exp, 0).UTC().Format(time.RFC3339)}})
	issued := TypeAccessToken
	if r.RequestedTokenType == TypeJWT {
		issued = TypeJWT
	}
	return ExchangeResponse{AccessToken: signed, IssuedTokenType: issued, TokenType: "Bearer", ExpiresIn: int(claims.Exp - claims.Iat), Scope: claims.Scope, account: claims.UID}, nil
}

// PackageActor identifica a quien presenta en el registro un token de CI. ErrInvalidToken no distingue el motivo.
func (e *Exchanger) PackageActor(ctx context.Context, raw string) (authz.Actor, error) {
	var none authz.Actor
	if len(raw) > MaxTokenBytes || strings.Count(raw, ".") != 2 {
		return none, ErrInvalidToken
	}
	claims, err := Verify(raw, e.keys.JWKS(ctx), VerifyOptions{Issuer: e.Issuer, Audience: e.RegistryAudience(), Now: e.now()})
	if err != nil {
		return none, ErrInvalidToken
	}
	id, ok := strings.CutPrefix(claims.ClientID, "ci:")
	polID, err := uuid.Parse(id)
	if !ok || err != nil {
		return none, ErrInvalidToken
	}
	pol, err := e.q.GetTrustPolicyForToken(rls.Maintenance(ctx, "registro de paquetes: la política de un token de CI"), polID) // idioma: no: motivo para los registros
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrInvalidToken
	}
	if err != nil {
		return none, err
	}
	hit, reason, err := e.ciCheck(rls.WithOrg(ctx, pol.OrgID), pol)
	if err != nil {
		return none, err
	}
	if reason != "" || hit.agent.ID.String() != claims.UID {
		return none, ErrInvalidToken
	}
	backer := uuid.Nil
	if pol.CreatedBy != nil {
		backer = *pol.CreatedBy
	}
	ts := authz.TokenScope{ID: pol.ID, Permissions: map[authz.Action]bool{}, ProjectIDs: map[uuid.UUID]bool{},
		PerProject: map[uuid.UUID]map[authz.Action]bool{}, Issuer: &backer}
	for _, s := range strings.Fields(claims.Scope) {
		parts := strings.Split(s, ":")
		if len(parts) != 3 || parts[0] != "package" {
			continue
		}
		act := authz.Action("package." + parts[2])
		project, err := uuid.Parse(parts[1])
		// Lo que la política ya no da, tampoco.
		// Como con cualquier token, leer el código o publicar permite instalar.
		if err != nil || !slices.Contains(pol.Permissions, string(act)) && !(act == authz.PackageRead &&
			(slices.Contains(pol.Permissions, string(authz.ProjectRead)) || slices.Contains(pol.Permissions, string(authz.PackagePublish)))) {
			continue
		}
		if pol.ProjectID != nil && *pol.ProjectID != project {
			continue
		}
		if ts.PerProject[project] == nil {
			ts.PerProject[project] = map[authz.Action]bool{}
		}
		ts.PerProject[project][act] = true
		ts.Permissions[act], ts.ProjectIDs[project] = true, true
	}
	if len(ts.ProjectIDs) == 0 { // sin proyectos, el alcance vacío significaría «todos»
		return none, ErrInvalidToken
	}
	return authz.ActorOf(hit.agent).WithToken(ts), nil
}
