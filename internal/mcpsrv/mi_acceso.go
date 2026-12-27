package mcpsrv

// `my_access`: con qué credencial entraste, qué lleva, qué puedes en un proyecto y cuánto cupo queda. Todo sale de la API
// (GET /user, /rate_limit y el proyecto) con los permisos de quien pregunta: lo que no deja leer, aquí tampoco sale.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/authz"
	"jighub/internal/enclaro"
)

func registerMyAccess(srv *mcp.Server, s *session) {
	add(srv, "my_access", "Tu acceso", "Tu credencial: permisos, proyectos, vencimiento y cupo; con project, tu rol. Úsala ante un 403 o 429.", true, s.myAccess)
}

type myAccessIn struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: además, tu rol y qué puedes hacer en él"`
}

// quotaWindow es un cubo de GET /api/v1/rate_limit.
type quotaWindow struct {
	Limit     int   `json:"limit"`
	Remaining int   `json:"remaining"`
	Reset     int64 `json:"reset"`
}

func (w quotaWindow) String() string {
	if w.Limit == 0 {
		return "sin tope"
	}
	wait := max(int(time.Until(time.Unix(w.Reset, 0)).Seconds()), 0)
	return "quedan " + strconv.Itoa(w.Remaining) + " de " + strconv.Itoa(w.Limit) + " por minuto; se repone en " + strconv.Itoa(wait) + " s"
}

// accessActions son las acciones que la API dice en `can` de un proyecto.
var accessActions = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectDeploy, authz.ProjectApprove, authz.ProjectSettings}

func (s *session) myAccess(ctx context.Context, in myAccessIn) (string, error) {
	base := ""
	if in.Project != "" {
		var err error
		if base, err = projectPath(in.Project); err != nil {
			return "", err
		}
	}
	t := newText(ctx, textInput{})
	kind := "un token personal"
	switch {
	case s.c.pr.App != uuid.Nil:
		kind = "la autorización de una aplicación (OAuth)"
	case s.c.pr.Actor.Kind == "agent":
		kind = "un token de agente"
	}
	t.line("Entraste con %s.", kind)
	s.accessCredential(ctx, t)

	var rate struct {
		Resources struct {
			Core          quotaWindow  `json:"core"`
			Agent         *quotaWindow `json:"agent"`
			OrgAgents     *quotaWindow `json:"org_agents"`
			Organizations []struct {
				Org string `json:"org"`
				quotaWindow
			} `json:"organizations"`
		} `json:"resources"`
	}
	if err := s.get(ctx, "/api/v1/rate_limit", &rate); err != nil {
		t.line("\nCupo: %s", err)
	} else {
		res := rate.Resources
		t.line("\nCupo de peticiones (esta consulta por MCP ya contó una): %s.", res.Core)
		if res.Agent != nil {
			t.line("- Tu parte como agente de la organización: %s.", res.Agent)
		}
		if res.OrgAgents != nil {
			t.line("- El común de los agentes de la organización: %s.", res.OrgAgents)
		}
		for _, o := range res.Organizations {
			t.line("- Rutas de la organización %s (lo comparten sus miembros): %s.", t.inline(o.Org, 80), o.quotaWindow)
		}
	}

	if base != "" {
		s.accessInProject(ctx, t, base, t.inline(in.Project, 200))
	}
	return t.finish(), nil
}

// responsible es quien responde por un agente, como lo da GET /api/v1/user: una persona u organización.
type responsible struct {
	Kind   string `json:"kind"` // user | org
	Handle string `json:"handle"`
}

// inCharge es «, a cargo de …» para después del nombre; vacío sin responsable.
func (r *responsible) inCharge() string {
	switch {
	case r == nil || r.Handle == "":
		return ""
	case r.Kind == "org":
		return ", a cargo de la organización " + r.Handle
	}
	return ", a cargo de @" + r.Handle
}

// accessCredential es lo de GET /api/v1/user, que pide user.read: sin él se dice lo que contestó, que trae cómo pedirlo.
func (s *session) accessCredential(ctx context.Context, t *text) {
	var me struct {
		Handle      string       `json:"handle"`
		Kind        string       `json:"kind"`
		Responsible *responsible `json:"responsible"`
		Token       *struct {
			Name         string    `json:"name"`
			Permissions  []string  `json:"permissions"`
			ProjectIDs   []string  `json:"project_ids"`
			ExpiresAt    time.Time `json:"expires_at"`
			Environments []string  `json:"deploy_environments"`
		} `json:"token"`
	}
	if err := s.get(ctx, "/api/v1/user", &me); err != nil {
		t.line("No se pueden leer los permisos, los proyectos a los que está limitada ni el vencimiento: %s", err)
		return
	}
	t.line("Eres %s%s.", person{me.Handle, me.Kind}, me.Responsible.inCharge())
	tok := me.Token
	if tok == nil {
		return
	}
	expires := "sin fecha de vencimiento"
	if !tok.ExpiresAt.IsZero() {
		expires = "vence el " + day(tok.ExpiresAt) + " UTC (en " + strconv.Itoa(max(int(time.Until(tok.ExpiresAt)/(24*time.Hour)), 0)) + " días)"
	}
	t.line("Credencial «%s», %s.", t.inline(tok.Name, 80), expires)
	t.line("\nPermisos que lleva (nunca dan más de lo que permite tu rol):")
	for _, p := range tok.Permissions {
		t.line("- %s: %s", p, authz.ActionLabel(authz.Action(p)))
	}
	if len(tok.Environments) > 0 {
		t.line("Los despliegues, solo en estos entornos: %s.", t.inline(strings.Join(tok.Environments, ", "), 400))
	}
	if len(tok.ProjectIDs) == 0 {
		t.line("\nProyectos: no está limitada a ninguno; llega a los que llegue tu cuenta.")
		return
	}
	// Los nombres salen de la lista de proyectos, que pide project.read; el que no esté en su primera página va por su id.
	var ps page[struct {
		ID   string `json:"id"`
		Org  string `json:"org"`
		Slug string `json:"slug"`
	}]
	_ = s.get(ctx, "/api/v1/projects?limit=100", &ps)
	names := map[string]string{}
	for _, p := range ps.Data {
		names[p.ID] = p.Org + "/" + p.Slug
	}
	t.line("\nLimitada a estos proyectos:")
	for _, id := range tok.ProjectIDs {
		name := names[id]
		if name == "" {
			name = "id " + id
		}
		t.line("- %s", name)
	}
}

// warnTokenExpiry es la línea de my_work cuando al token le quedan menos de 7 días, como la cabecera Jighub-Token-Expires de
// la API. Sale de la credencial ya validada, así que no pide user.read. El de una aplicación (OAuth) se renueva solo.
func (s *session) warnTokenExpiry(t *text, responsible string) {
	expires := s.c.pr.Token.ExpiresAt
	if s.c.pr.App != uuid.Nil || !expires.Valid || time.Until(expires.Time) >= 7*24*time.Hour {
		return
	}
	left := "menos de un día"
	switch days := int(time.Until(expires.Time) / (24 * time.Hour)); {
	case days == 1:
		left = "1 día"
	case days > 1:
		left = strconv.Itoa(days) + " días"
	}
	what := "Se renueva en la web, en Ajustes → Máquinas y claves → Tokens."
	if s.c.pr.Actor.Kind == "agent" {
		who := "tu responsable"
		if responsible != "" {
			who += " (@" + responsible + ")"
		}
		what = "Tú no puedes renovarlo: díselo a " + who + ", que lo renueva o te da otro."
	}
	t.line("Aviso: tu token vence en %s (el %s UTC). %s", left, day(expires.Time), what)
}

func (s *session) accessInProject(ctx context.Context, t *text, base, project string) {
	var p struct {
		Visibility string   `json:"visibility"`
		Role       string   `json:"role"`
		Can        []string `json:"can"`
	}
	if err := s.get(ctx, base, &p); err != nil {
		t.line("\nEn %s: %s", project, err)
		return
	}
	role := "sin rol"
	if p.Role != "" {
		role = "rol " + rolDicho(p.Role)
	}
	var yes, no []string
	for _, a := range accessActions {
		label := string(a) + " (" + authz.ActionLabel(a) + ")"
		if slices.Contains(p.Can, string(a)) {
			yes = append(yes, label)
		} else {
			no = append(no, label)
		}
	}
	t.line("\nEn %s (%s), %s.", project, enclaro.Visibilidad(p.Visibility), role)
	if len(yes) > 0 {
		t.line("Puedes: %s.", strings.Join(yes, ", "))
	}
	if len(no) > 0 {
		t.line("No puedes: %s.", strings.Join(no, ", "))
	}
	t.line("Si ahora te deja entrar cambios (horario y otros frenos) lo dice can_land.")
}
