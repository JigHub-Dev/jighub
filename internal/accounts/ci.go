package accounts

// Identidad de CI: las políticas de confianza que dejan a un trabajo de CI cambiar su token OIDC por uno corto de jighub, como un
// agente, sin guardar secretos (docs/CUENTAS-Y-PERMISOS.md, «Identidad de CI»). Aquí están las altas, bajas y la prueba; el
// intercambio mismo vive en internal/tokens y las reglas de los patrones en internal/citrust.
//
// Quién: solo personas con sesión (nunca un agente ni un token) con permiso de ajustes del proyecto, o dueños de la organización
// para una política de toda la organización. Además hay que poder manejar al agente (su responsable, o un mantenedor de la
// organización responsable): una política no sirve para prestarse el agente de otra persona. Cada cambio se audita en la misma
// transacción (ci.trust.*); el intercambio se audita en internal/tokens (ci.exchange) y nunca lleva el token.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// CITarget es dónde vale una política: un proyecto o toda la organización (Project nil).
type CITarget struct {
	Org     store.Organization
	Project *store.Project
}

func (t CITarget) resource() (authz.Action, authz.Resource, string, string) {
	if t.Project != nil {
		return authz.ProjectSettings, authz.ProjectRes(*t.Project), "project", t.Org.Slug + "/" + t.Project.Slug
	}
	return authz.OrgSettings, authz.OrgRes(t.Org.ID), "org", t.Org.Slug
}

// ciGate exige una persona con sesión y el permiso de ajustes del destino.
func (s *Service) ciGate(ctx context.Context, c Caller, t CITarget) error {
	act, res, kind, id := t.resource()
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return s.denied(ctx, c, &t.Org.ID, act, kind, id)
	}
	return s.must(ctx, c, act, res, &t.Org.ID, kind, id)
}

// ciPermit es ciGate vuelto a mirar ya con el cerrojo de acceso.
func (s *Service) ciPermit(c Caller, t CITarget) permit {
	act, res, kind, id := t.resource()
	return s.allowed(c, act, res, t.Org.ID, kind, id)
}

// CIPolicyInput es el formulario de una política.
type CIPolicyInput struct {
	Name        string
	IssuerKey   string // github, gitlab o custom
	IssuerURL   string // solo con custom
	Audience    string
	Subject     string // un patrón de sub por línea
	Extra       string // «claim = patrón» por línea
	AgentHandle string
	Permissions []authz.Action
	TTLSeconds  int
}

// CIPolicy es una política con lo que la pantalla necesita.
type CIPolicy struct {
	store.TrustPolicy
	AgentHandle string
	ProjectSlug string
	ProjectName string
	IssuerKind  string
	Conditions  citrust.Conditions
	Inherited   bool // vista de un proyecto: la política es de toda la organización
}

func ciPolicy(p store.TrustPolicy, agent, slug, name string) CIPolicy {
	var cond citrust.Conditions
	_ = json.Unmarshal(p.Conditions, &cond)
	return CIPolicy{TrustPolicy: p, AgentHandle: agent, ProjectSlug: slug, ProjectName: name, IssuerKind: citrust.KindOf(p.Issuer), Conditions: cond}
}

// CreateCITrust crea una política de confianza.
func (s *Service) CreateCITrust(ctx context.Context, c Caller, t CITarget, in CIPolicyInput) (store.TrustPolicy, error) {
	if err := s.ciGate(ctx, c, t); err != nil {
		return store.TrustPolicy{}, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return store.TrustPolicy{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return store.TrustPolicy{}, invalid("Ponle un nombre a la política (hasta 80 caracteres), por ejemplo «Despliegue desde main».")
	}
	issuer := strings.TrimSpace(in.IssuerURL)
	if k, ok := citrust.KnownByKey(in.IssuerKey); ok {
		issuer = k.URL
	} else if in.IssuerKey != citrust.KindCustom {
		return store.TrustPolicy{}, invalid("Elige el emisor del token de CI.")
	}
	if err := d.Client.CheckIssuer(issuer); err != nil {
		return store.TrustPolicy{}, invalid("%s", capitalize(err.Error())+".")
	}
	in.Audience = strings.TrimSpace(in.Audience)
	if err := citrust.CheckAudience(in.Audience); err != nil {
		return store.TrustPolicy{}, invalid("%s", capitalize(err.Error())+".")
	}
	kind := citrust.KindOf(issuer)
	cond, err := citrust.Parse(kind, in.Subject, in.Extra)
	if err != nil {
		return store.TrustPolicy{}, invalid("%s", capitalize(err.Error())+".")
	}
	perms, err := citrust.NormalizePermissions(in.Permissions)
	if err != nil {
		return store.TrustPolicy{}, invalid("%s", capitalize(err.Error())+".")
	}
	ttl, err := citrust.ClampTTL(in.TTLSeconds)
	if err != nil {
		return store.TrustPolicy{}, invalid("%s", capitalize(err.Error())+".")
	}
	agent, err := s.ciAgent(ctx, c, t, in.AgentHandle)
	if err != nil {
		return store.TrustPolicy{}, err
	}
	if kind == citrust.KindCustom { // un emisor propio se comprueba una vez; GitHub y GitLab se conocen
		if err := d.Client.CheckWorkloadIssuer(ctx, issuer); err != nil {
			return store.TrustPolicy{}, invalid("No pude leer las claves de ese emisor (%s). Revisa la dirección: debe publicar /.well-known/openid-configuration.", err.Error())
		}
	}
	rawCond, err := json.Marshal(cond)
	if err != nil {
		return store.TrustPolicy{}, err
	}
	var pol store.TrustPolicy
	err = s.locked(ctx, t.Org.ID, s.ciPermit(c, t), receivers(agent), func(ctx context.Context, q *store.Queries) error {
		if err := stillEnabled(ctx, q, agent.ID); err != nil {
			return err
		}
		n, err := q.CountTrustPolicies(ctx, t.Org.ID)
		if err != nil {
			return err
		}
		if n >= citrust.MaxPolicies {
			return invalid("La organización ya tiene %d políticas de CI, que es el máximo. Borra las que no uses.", citrust.MaxPolicies)
		}
		by := c.Actor.ID
		var pid *uuid.UUID
		if t.Project != nil {
			pid = &t.Project.ID
		}
		if pol, err = q.CreateTrustPolicy(ctx, store.CreateTrustPolicyParams{OrgID: t.Org.ID, ProjectID: pid, Name: in.Name, Issuer: issuer, Audience: in.Audience,
			Conditions: rawCond, AgentID: agent.ID, Permissions: perms, TtlSeconds: int32(ttl / time.Second), CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &t.Org.ID, Action: audit.CITrustCreated, ResourceKind: "trust_policy", ResourceID: pol.ID.String(), IP: c.IP,
			Detail: ciDetail(t, pol, agent.Handle, cond)}.By(c.Actor))
	})
	if isUnique(err) {
		return store.TrustPolicy{}, conflict("Ya hay una política llamada «%s» en esta organización.", in.Name)
	}
	if err == nil {
		MailPendingApproval(ctx, s.q, pol.ID)
	}
	return pol, err
}

func ciDetail(t CITarget, p store.TrustPolicy, agent string, cond citrust.Conditions) map[string]any {
	d := map[string]any{"nombre": p.Name, "emisor": p.Issuer, "audiencia": p.Audience, "agente": agent, "permisos": p.Permissions,
		"segundos": p.TtlSeconds, "condiciones": cond}
	if t.Project != nil {
		d["proyecto"] = t.Org.Slug + "/" + t.Project.Slug
	}
	return d
}

// ciAgent valida al agente de una política: es un agente, está activo, tiene responsable, quien pide puede manejarlo y tiene acceso
// a donde la política vale.
func (s *Service) ciAgent(ctx context.Context, c Caller, t CITarget, handle string) (store.User, error) {
	handle = strings.ToLower(strings.TrimSpace(handle))
	if handle == "" {
		return store.User{}, invalid("Elige el agente de jighub en el que se convierte el trabajo de CI.")
	}
	agent, err := s.q.GetUserByHandle(ctx, handle)
	if err != nil || agent.Kind != "agent" || !s.az.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(agent)) {
		// Mismo mensaje para «no existe», «no es un agente» y «no es tuyo»: no se descubre qué agentes hay.
		return store.User{}, invalid("No encuentro ese agente entre los que puedes manejar. Créalo antes en Ajustes → Agentes (o en la organización).")
	}
	if agent.DisabledAt.Valid {
		return store.User{}, invalid("Ese agente está desactivado.")
	}
	switch {
	case agent.ResponsibleUserID != nil:
		resp, err := s.q.GetUser(ctx, *agent.ResponsibleUserID)
		if err != nil || resp.DisabledAt.Valid {
			return store.User{}, invalid("El responsable de ese agente está desactivado: un agente de CI necesita una persona responsable activa.")
		}
	case agent.ResponsibleOrgID != nil:
		if *agent.ResponsibleOrgID != t.Org.ID {
			return store.User{}, invalid("Ese agente es responsabilidad de otra organización.")
		}
	default:
		return store.User{}, invalid("Ese agente no tiene responsable: un agente de CI siempre responde ante una persona o una organización.")
	}
	ag := authz.ActorOf(agent)
	if t.Project != nil {
		if !s.az.Can(ctx, ag, authz.ProjectRead, authz.ProjectRes(*t.Project)) {
			return store.User{}, invalid("Ese agente todavía no tiene acceso a este proyecto: dale un rol en Ajustes → Acceso y vuelve.")
		}
	} else if role, err := s.az.OrgRole(ctx, ag, t.Org.ID); err != nil {
		return store.User{}, err
	} else if role == authz.RoleNone {
		return store.User{}, invalid("Ese agente no es de la organización: añádelo primero.")
	}
	return agent, nil
}

// CIAgents lista los agentes que quien pide puede poner en una política de este destino.
func (s *Service) CIAgents(ctx context.Context, c Caller, t CITarget) ([]store.User, error) {
	if err := s.ciGate(ctx, c, t); err != nil {
		return nil, err
	}
	mine, err := s.q.ListAgentsOfUser(ctx, &c.Actor.ID)
	if err != nil {
		return nil, err
	}
	theirs, err := s.q.ListAgentsOfOrg(ctx, &t.Org.ID)
	if err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]bool{}
	var out []store.User
	for _, a := range append(mine, theirs...) {
		if seen[a.ID] || a.DisabledAt.Valid || !s.az.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(a)) {
			continue
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	return out, nil
}

// CIPolicies lista las políticas del destino. En un proyecto incluye las de toda la organización, marcadas como heredadas.
func (s *Service) CIPolicies(ctx context.Context, c Caller, t CITarget) ([]CIPolicy, error) {
	if err := s.ciGate(ctx, c, t); err != nil {
		return nil, err
	}
	// Antes de enseñarlas: las de quien ya no puede se ven caducadas (y lo quedan).
	if _, err := citrust.ExpireStale(ctx, s.q, s.az, &t.Org.ID); err != nil {
		return nil, err
	}
	var out []CIPolicy
	if t.Project != nil {
		rows, err := s.q.ListTrustPoliciesOfProject(ctx, store.ListTrustPoliciesOfProjectParams{OrgID: t.Org.ID, ProjectID: &t.Project.ID})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			p := ciPolicy(trustPolicyOf(r), r.AgentHandle, r.ProjectSlug, r.ProjectName)
			p.Inherited = r.ProjectID == nil
			out = append(out, p)
		}
		return out, nil
	}
	rows, err := s.q.ListTrustPoliciesOfOrg(ctx, t.Org.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, ciPolicy(store.TrustPolicy{ID: r.ID, OrgID: r.OrgID, ProjectID: r.ProjectID, Name: r.Name, Issuer: r.Issuer, Audience: r.Audience,
			Conditions: r.Conditions, AgentID: r.AgentID, Permissions: r.Permissions, TtlSeconds: r.TtlSeconds, Enabled: r.Enabled, CreatedBy: r.CreatedBy,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt}, r.AgentHandle, r.ProjectSlug, r.ProjectName))
	}
	return out, nil
}

func trustPolicyOf(r store.ListTrustPoliciesOfProjectRow) store.TrustPolicy {
	return store.TrustPolicy{ID: r.ID, OrgID: r.OrgID, ProjectID: r.ProjectID, Name: r.Name, Issuer: r.Issuer, Audience: r.Audience, Conditions: r.Conditions,
		AgentID: r.AgentID, Permissions: r.Permissions, TtlSeconds: r.TtlSeconds, Enabled: r.Enabled, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt}
}

// ciOwn carga una política y comprueba que es del destino: desde un proyecto solo se tocan las de ese proyecto.
func (s *Service) ciOwn(ctx context.Context, q *store.Queries, t CITarget, id uuid.UUID) (store.TrustPolicy, error) {
	p, err := q.GetTrustPolicy(ctx, store.GetTrustPolicyParams{ID: id, OrgID: t.Org.ID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.Project != nil && (p.ProjectID == nil || *p.ProjectID != t.Project.ID)) {
		return p, notFound("Esa política no existe.")
	}
	return p, err
}

// SetCITrustEnabled pausa o reactiva una política.
func (s *Service) SetCITrustEnabled(ctx context.Context, c Caller, t CITarget, id uuid.UUID, enabled bool) error {
	if err := s.ciGate(ctx, c, t); err != nil {
		return err
	}
	var agent store.User
	var to []uuid.UUID
	if enabled { // reactivar pide lo mismo que confirmar; pausar, solo los ajustes
		var err error
		if _, agent, err = s.ciPolicyAgent(ctx, c, t, id); err != nil {
			return err
		}
		// Las de quien ya no puede quedan caducadas antes de mirar el plazo.
		if _, err := citrust.ExpireStale(ctx, s.q, s.az, &t.Org.ID); err != nil {
			return err
		}
		to = receivers(agent)
	}
	return s.locked(ctx, t.Org.ID, s.ciPermit(c, t), to, func(ctx context.Context, q *store.Queries) error {
		p, err := s.ciOwn(ctx, q, t, id)
		if err != nil {
			return err
		}
		if enabled {
			if err := stillEnabled(ctx, q, agent.ID); err != nil {
				return err
			}
			if p.CreatedBy == nil || !p.ExpiresAt.Time.After(s.now()) {
				return invalid("Esa política está caducada o sin confirmar: reactivarla no la hace valer. Confírmala primero.")
			}
		}
		if _, err := q.SetTrustPolicyEnabled(ctx, store.SetTrustPolicyEnabledParams{ID: p.ID, OrgID: t.Org.ID, Enabled: enabled}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &t.Org.ID, Action: audit.CITrustUpdated, ResourceKind: "trust_policy", ResourceID: p.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": p.Name, "activa": enabled}}.By(c.Actor))
	})
}

// ciPolicyAgent carga una política del destino y valida a su agente como al crearla.
func (s *Service) ciPolicyAgent(ctx context.Context, c Caller, t CITarget, id uuid.UUID) (store.TrustPolicy, store.User, error) {
	pol, err := s.ciOwn(ctx, s.q, t, id)
	if err != nil {
		return pol, store.User{}, err
	}
	agent, err := s.q.GetUser(ctx, pol.AgentID)
	if err != nil {
		return pol, agent, err
	}
	at := t
	if pol.ProjectID != nil {
		p, err := s.q.GetProjectByID(ctx, *pol.ProjectID)
		if err != nil {
			return pol, agent, err
		}
		at.Project = &p
	}
	_, err = s.ciAgent(ctx, c, at, agent.Handle)
	return pol, agent, err
}

// ConfirmCITrust deja a quien lo pide respondiendo por la política durante otro plazo: hace falta para una sin creadora
// conocida, caducada o cortada porque alguien se fue. Pide lo mismo que crearla.
func (s *Service) ConfirmCITrust(ctx context.Context, c Caller, t CITarget, id uuid.UUID) error {
	if err := s.ciGate(ctx, c, t); err != nil {
		return err
	}
	pol, agent, err := s.ciPolicyAgent(ctx, c, t, id)
	if err != nil {
		return err
	}
	err = s.locked(ctx, t.Org.ID, s.ciPermit(c, t), receivers(agent), func(ctx context.Context, q *store.Queries) error {
		if err := stillEnabled(ctx, q, agent.ID); err != nil {
			return err
		}
		by := c.Actor.ID
		if _, err := q.ConfirmTrustPolicy(ctx, store.ConfirmTrustPolicyParams{ID: pol.ID, OrgID: t.Org.ID, CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &t.Org.ID, Action: audit.CITrustConfirmed, ResourceKind: "trust_policy", ResourceID: pol.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": pol.Name, "agente": agent.Handle}}.By(c.Actor))
	})
	// Confirmar cambia quién responde por ella: la de un dueño que confirma otra persona puede pasar a esperar.
	if err == nil {
		MailPendingApproval(ctx, s.q, pol.ID)
	}
	return err
}

// DeleteCITrust borra una política: los trabajos de CI que la usaban dejan de poder cambiar su token.
func (s *Service) DeleteCITrust(ctx context.Context, c Caller, t CITarget, id uuid.UUID) error {
	if err := s.ciGate(ctx, c, t); err != nil {
		return err
	}
	return s.locked(ctx, t.Org.ID, s.ciPermit(c, t), nil, func(ctx context.Context, q *store.Queries) error {
		p, err := s.ciOwn(ctx, q, t, id)
		if err != nil {
			return err
		}
		if _, err := q.DeleteTrustPolicy(ctx, store.DeleteTrustPolicyParams{ID: p.ID, OrgID: t.Org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &t.Org.ID, Action: audit.CITrustDeleted, ResourceKind: "trust_policy", ResourceID: p.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": p.Name, "emisor": p.Issuer}}.By(c.Actor))
	})
}

// CIEvent es un evento reciente de la identidad de CI.
type CIEvent struct {
	At       time.Time
	Action   string
	Resource string
	Result   string
	Policy   string // nombre de la política que casó, si lo dice el evento
	Subject  string
	IP       string
}

// CIEvents lista los eventos recientes (30 días) de las políticas del destino; sin el token, solo lo que el evento dice.
func (s *Service) CIEvents(ctx context.Context, c Caller, t CITarget, pols []CIPolicy) ([]CIEvent, error) {
	if err := s.ciGate(ctx, c, t); err != nil {
		return nil, err
	}
	p := store.ListCIEventsParams{OrgID: t.Org.ID, Lim: 15}
	if t.Project != nil {
		p.Ids = []string{}
		for _, pol := range pols {
			p.Ids = append(p.Ids, pol.ID.String())
		}
	}
	rows, err := s.q.ListCIEvents(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]CIEvent, 0, len(rows))
	for _, r := range rows {
		var d struct {
			Policy  string `json:"politica"`
			Name    string `json:"nombre"`
			Subject string `json:"sub"`
		}
		_ = json.Unmarshal(r.Detail, &d)
		name := d.Policy
		if name == "" {
			name = d.Name
		}
		out = append(out, CIEvent{At: r.At.Time, Action: r.Action, Resource: r.ResourceID, Result: r.Result, Policy: name, Subject: d.Subject, IP: r.Ip})
	}
	return out, nil
}

// ---- prueba ----

// CITestPolicy es el veredicto de una política sobre el token de muestra.
type CITestPolicy struct {
	Name    string
	Project string
	Paused  bool
	Match   bool
	Reasons []string // por qué no casa, sin repetir valores del token
}

// CIClaim es un claim del token de muestra, para escribir condiciones mirando lo que el emisor manda.
type CIClaim struct {
	Name  string
	Value string
}

// CITestResult es lo que la prueba cuenta del token de muestra. El token no se guarda ni se vuelve a mostrar.
type CITestResult struct {
	Issuer     string
	Signature  string // verificada | sin verificar (con el motivo)
	SignedOK   bool
	Expired    bool
	ExpiresAt  time.Time
	Audience   []string
	Claims     []CIClaim
	Policies   []CITestPolicy
	Matches    int
	NoPolicies bool // ninguna política del destino es de ese emisor
}

// CITest evalúa un token de muestra contra las políticas del destino sin guardar nada ni dar un token a cambio: ni lo consume
// (el `jti` no se anota) ni lo registra. Acepta un token ya vencido (lo dice) y también uno cuya firma no se pudo comprobar, que
// se marca como no verificado: sirve para depurar las condiciones.
func (s *Service) CITest(ctx context.Context, c Caller, t CITarget, raw string) (CITestResult, error) {
	var res CITestResult
	if err := s.ciGate(ctx, c, t); err != nil {
		return res, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return res, err
	}
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "Bearer "))
	iss, ok := sso.PeekIssuer(raw)
	if !ok {
		return res, invalid("Eso no parece un token de CI (un JWT con tres partes separadas por puntos).")
	}
	res.Issuer = iss
	pols, err := s.CIPolicies(ctx, c, t)
	if err != nil {
		return res, err
	}
	var same []CIPolicy
	for _, p := range pols {
		if p.Issuer == iss {
			same = append(same, p)
		}
	}
	res.NoPolicies = len(same) == 0
	claims, _ := sso.PeekClaims(raw)
	res.Signature = "sin verificar: ninguna política de este destino es de ese emisor"
	if !res.NoPolicies { // solo se llama a emisores que una persona dio de alta
		tok, err := d.Client.VerifyWorkload(ctx, iss, raw, sso.WorkloadCheck{SkipTime: true})
		if err != nil {
			res.Signature = "sin verificar: " + ciReason(err)
		} else {
			res.Signature, res.SignedOK, claims = "verificada con las claves del emisor", true, tok.Claims
		}
	}
	if aud, ok := claims["aud"]; ok {
		switch a := aud.(type) {
		case string:
			res.Audience = []string{a}
		case []any:
			for _, x := range a {
				if str, ok := x.(string); ok {
					res.Audience = append(res.Audience, str)
				}
			}
		}
	}
	if exp, ok := claims["exp"].(float64); ok {
		res.ExpiresAt = time.Unix(int64(exp), 0)
		res.Expired = res.ExpiresAt.Add(sso.WorkloadSkew).Before(s.now())
	}
	for name, v := range claims {
		if str, ok := v.(string); ok && len(str) <= 200 {
			res.Claims = append(res.Claims, CIClaim{Name: name, Value: str})
		}
	}
	sort.Slice(res.Claims, func(i, j int) bool { return res.Claims[i].Name < res.Claims[j].Name })
	for _, p := range same {
		v := CITestPolicy{Name: p.Name, Paused: !p.Enabled, Match: true}
		if p.ProjectSlug != "" {
			v.Project = p.ProjectSlug
		}
		if !contains(res.Audience, p.Audience) {
			v.Match = false
			v.Reasons = append(v.Reasons, fmt.Sprintf("la audiencia (aud) del token no incluye «%s»", p.Audience))
		}
		for _, name := range p.Conditions.Failing(claims) {
			v.Match = false
			v.Reasons = append(v.Reasons, fmt.Sprintf("el claim «%s» no cumple ningún patrón de la política", name))
		}
		if !res.SignedOK {
			v.Match = false
			v.Reasons = append(v.Reasons, "la firma no se pudo verificar")
		}
		if res.Expired {
			v.Reasons = append(v.Reasons, "el token de muestra ya venció (la prueba lo acepta; el intercambio real no)")
		}
		if v.Match && !v.Paused {
			res.Matches++
		}
		res.Policies = append(res.Policies, v)
	}
	s.au.Log(ctx, audit.Event{OrgID: &t.Org.ID, Action: audit.CITrustTested, ResourceKind: "trust_policy", IP: c.IP,
		Detail: map[string]any{"emisor": iss, "politicas": len(same), "casan": res.Matches, "firma": res.SignedOK}}.By(c.Actor))
	return res, nil
}

// ciReason resume un error de verificación sin detalles que no ayuden a quien prueba.
func ciReason(err error) string {
	msg := err.Error()
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return msg
}
