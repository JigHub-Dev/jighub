package oauthsrv

import (
	"slices"
	"sort"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/scope"
)

// Los alcances de OAuth son los permisos de token de authz (authz.TokenGrantable), con los mismos nombres: `project.read`,
// `project.comment`… Un alcance nunca da más de lo que la persona puede: authz.Can los intersecta con sus derechos.

// ScopeInfo explica un alcance a la persona que consiente.
type ScopeInfo struct {
	Scope string
	Label string // lo que la aplicación podrá hacer, en una frase
	Risk  bool   // cambia cosas importantes: se destaca en la pantalla de consentimiento
}

var scopeText = map[authz.Action]ScopeInfo{
	authz.ProjectRead:        {Label: "Leer código, historia, issues y propuestas de tus proyectos"},
	authz.ProjectComment:     {Label: "Comentar en issues, propuestas y cambios en tu nombre"},
	authz.ProjectPropose:     {Label: "Abrir propuestas y cambios en tu nombre"},
	authz.ProjectLand:        {Label: "Entrar cambios al tronco de tus proyectos", Risk: true},
	authz.ProjectChecks:      {Label: "Reportar estados de CI sobre los cambios"},
	authz.ProjectDeploy:      {Label: "Apuntar despliegues y moverlos de estado en tu nombre", Risk: true},
	authz.ProjectApprove:     {Label: "Aprobar cambios en zonas protegidas en tu nombre", Risk: true},
	authz.ProjectSettings:    {Label: "Cambiar los ajustes de tus proyectos", Risk: true},
	authz.ProjectVisibility:  {Label: "Publicar proyectos y tableros, cambiar quién los ve y encender sitios", Risk: true},
	authz.ProjectArchive:     {Label: "Archivar y reabrir proyectos", Risk: true},
	authz.ProjectRename:      {Label: "Renombrar proyectos", Risk: true},
	authz.OrgExport:          {Label: "Descargar los datos de tus organizaciones: miembros, equipos, accesos y tableros", Risk: true},
	authz.OrgAnnounce:        {Label: "Publicar y quitar el aviso de tus organizaciones para sus miembros", Risk: true},
	authz.OrgTeams:           {Label: "Crear equipos y poner o quitar personas en tus organizaciones (un agente solo pide las altas)", Risk: true},
	authz.OrgProperties:      {Label: "Definir las propiedades de los proyectos de tus organizaciones", Risk: true},
	authz.OrgInvites:         {Label: "Invitar con un enlace a tus organizaciones", Risk: true},
	authz.ProjectInvites:     {Label: "Invitar con un enlace a tus proyectos", Risk: true},
	authz.OrgCollections:     {Label: "Crear, cambiar y borrar colecciones de tus organizaciones", Risk: true},
	authz.UserProfile:        {Label: "Cambiar tu perfil público y sus listas", Risk: true},
	authz.UserBlocks:         {Label: "Ver a quién tienes bloqueado, y bloquear y desbloquear en tu nombre", Risk: true},
	authz.UserNotifySettings: {Label: "Cambiar qué avisos te llegan por correo y qué agentes silencias", Risk: true},
	authz.AccountSessions:    {Label: "Ver y cerrar tus sesiones, máquinas, aplicaciones y tokens y los de tus agentes", Risk: true},
	authz.OrgProjectCreate:   {Label: "Crear proyectos en tus organizaciones", Risk: true},
	authz.ProjectCreate:      {Label: "Crear proyectos nuevos vacíos en tus organizaciones", Risk: true},
	authz.OrgRead:            {Label: "Ver tus organizaciones y quiénes son sus miembros"},
	authz.UserRead:           {Label: "Ver tu perfil"},
	authz.UserNotifications:  {Label: "Marcar tus avisos como leídos"},
	authz.UserCommunity:      {Label: "Destacar y observar proyectos en tu nombre"},
	authz.UserSnippets:       {Label: "Guardar y cambiar tus fragmentos", Risk: true},
	authz.PackageRead:        {Label: "Instalar los paquetes de tus proyectos"},
	authz.PackagePublish:     {Label: "Publicar y retirar paquetes en tu nombre", Risk: true},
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
			if i.Label == "" {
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
