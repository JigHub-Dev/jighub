package oauthsrv

import (
	"context"
	"slices"
	"sort"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/scope"
	"jighub/internal/textos"
)

// Los alcances de OAuth son los permisos de token de authz (authz.TokenGrantable), con los mismos nombres: `project.read`,
// `project.comment`… Un alcance nunca da más de lo que la persona puede: authz.Can los intersecta con sus derechos.

// ScopeInfo explica un alcance a la persona que consiente.
type ScopeInfo struct {
	Scope string
	Label string // lo que la aplicación podrá hacer, en una frase (en español: es lo que da la API)
	Risk  bool   // cambia cosas importantes: se destaca en la pantalla de consentimiento
	Text  idioma.Texto
}

// Name es Label en el idioma de ctx.
func (i ScopeInfo) Name(ctx context.Context) string {
	if i.Text == (idioma.Texto{}) {
		return i.Label
	}
	return i.Text.T(ctx)
}

var scopeText = map[authz.Action]ScopeInfo{
	authz.ProjectRead:        {Text: textos.CuentasOauthPermisoLeer},
	authz.ProjectComment:     {Text: textos.CuentasOauthPermisoComentar},
	authz.ProjectPropose:     {Text: textos.CuentasOauthPermisoProponer},
	authz.ProjectLand:        {Text: textos.CuentasOauthPermisoLand, Risk: true},
	authz.ProjectChecks:      {Text: textos.CuentasOauthPermisoCI},
	authz.ProjectDeploy:      {Text: textos.CuentasOauthPermisoDespliegues, Risk: true},
	authz.ProjectApprove:     {Text: textos.CuentasOauthPermisoAprobar, Risk: true},
	authz.ProjectSettings:    {Text: textos.CuentasOauthPermisoAjustes, Risk: true},
	authz.ProjectVisibility:  {Text: textos.CuentasOauthPermisoVisibilidad, Risk: true},
	authz.ProjectArchive:     {Text: textos.CuentasOauthPermisoArchivar, Risk: true},
	authz.ProjectRename:      {Text: textos.CuentasOauthPermisoRenombrar, Risk: true},
	authz.OrgExport:          {Text: textos.CuentasOauthPermisoExportarOrg, Risk: true},
	authz.OrgAnnounce:        {Text: textos.CuentasOauthPermisoAvisoOrg, Risk: true},
	authz.OrgTeams:           {Text: textos.CuentasOauthPermisoEquipos, Risk: true},
	authz.OrgProperties:      {Text: textos.CuentasOauthPermisoPropiedades, Risk: true},
	authz.OrgInvites:         {Text: textos.CuentasOauthPermisoInvitarOrg, Risk: true},
	authz.ProjectInvites:     {Text: textos.CuentasOauthPermisoInvitarProyecto, Risk: true},
	authz.OrgCollections:     {Text: textos.CuentasOauthPermisoColecciones, Risk: true},
	authz.UserProfile:        {Text: textos.CuentasOauthPermisoPerfil, Risk: true},
	authz.UserBlocks:         {Text: textos.CuentasOauthPermisoBloqueos, Risk: true},
	authz.UserNotifySettings: {Text: textos.CuentasOauthPermisoAvisosCorreo, Risk: true},
	authz.AccountSessions:    {Text: textos.CuentasOauthPermisoSesiones, Risk: true},
	authz.OrgProjectCreate:   {Text: textos.CuentasOauthPermisoCrearEnOrg, Risk: true},
	authz.ProjectCreate:      {Text: textos.CuentasOauthPermisoCrearVacios, Risk: true},
	authz.OrgRead:            {Text: textos.CuentasOauthPermisoVerOrgs},
	authz.UserRead:           {Text: textos.CuentasOauthPermisoVerPerfil},
	authz.UserNotifications:  {Text: textos.CuentasOauthPermisoLeidos},
	authz.UserCommunity:      {Text: textos.CuentasOauthPermisoDestacar},
	authz.PackageRead:        {Text: textos.CuentasOauthPermisoInstalarPaquetes},
	authz.PackagePublish:     {Text: textos.CuentasOauthPermisoPublicarPaquetes, Risk: true},
	authz.UserReplies:        {Text: textos.CuentasOauthPermisoRespuestas},
	authz.ProjectExport:      {Text: textos.CuentasOauthPermisoExportarProyecto},
	authz.IssuesExport:       {Text: textos.CuentasOauthPermisoExportarIssues},
	authz.IssuesImport:       {Text: textos.CuentasOauthPermisoImportarIssues},
}

// dynamicScopes son los únicos alcances que un cliente registrado dinámicamente (RFC 7591, sin dueño) puede pedir: lectura,
// comentarios y propuestas. Entrar cambios, aprobar, ajustar o crear proyectos exigen una aplicación con dueño, o que la
// persona los marque al autorizar un cliente MCP (mcp_opcionales.go).
var dynamicScopes = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.OrgRead, authz.UserRead}

// defaultScopes es lo que se concede si la aplicación no pide alcances: solo lectura.
var defaultScopes = []authz.Action{authz.ProjectRead, authz.OrgRead, authz.UserRead}

// Describe devuelve los alcances con su explicación, en el orden de authz.TokenGrantable. Un alcance desconocido se omite.
func Describe(scopes []string) []ScopeInfo {
	have := map[string]bool{}
	for _, sc := range scopes {
		have[sc] = true
	}
	var out []ScopeInfo
	for _, a := range slices.Concat(authz.TokenGrantable, authz.TokenMarked) {
		if have[string(a)] {
			i := scopeText[a]
			i.Scope = string(a)
			switch {
			case i.Text != (idioma.Texto{}):
				i.Label = i.Text.En(idioma.ES)
			case i.Label == "":
				i.Label = authz.ActionLabel(a)
			}
			out = append(out, i)
		}
	}
	return out
}

// AllScopes son todos los alcances que una aplicación con dueño puede pedir.
func AllScopes() []ScopeInfo {
	var all []string
	for _, a := range authz.TokenGrantable {
		all = append(all, string(a))
	}
	return Describe(all)
}

// ParseScopes separa una lista de alcances por espacios, sin repetir y en un orden estable. Devuelve ok falso si alguno no puede
// ir en un token.
func ParseScopes(raw string) (scopes []string, ok bool) {
	seen := map[string]bool{}
	for _, f := range strings.Fields(raw) {
		if !authz.IsTokenGrantable(authz.Action(f)) {
			return nil, false
		}
		if !seen[f] {
			seen[f] = true
			scopes = append(scopes, f)
		}
	}
	sort.Strings(scopes)
	return scopes, true
}

func actionStrings(l []authz.Action) []string {
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = string(a)
	}
	sort.Strings(out)
	return out
}

// subset dice si todos los de a están en b.
func subset(a, b []string) bool {
	for _, x := range a {
		if !contains(b, x) {
			return false
		}
	}
	return true
}

// intersect devuelve lo que conceden a la vez los alcances de a y de b (scope.Intersect: `land` entero en uno y un tronco en el
// otro es ese tronco).
func intersect(a, b []string) []string { return scope.Intersect(a, b) }
