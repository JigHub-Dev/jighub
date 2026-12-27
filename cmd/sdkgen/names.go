package main

import (
	"regexp"
	"strings"
	"unicode"

	"jighub/internal/api"
)

// serviceDef nombra el servicio de una etiqueta de la especificación. `primary` son los sustantivos de ruta que el servicio ya
// da por sabidos: no entran en el nombre de sus métodos (Changes.List, no Changes.ListChanges).
type serviceDef struct {
	Name    string
	Primary []string
}

// services traduce las etiquetas (en español) a servicios del SDK. Una etiqueta que no esté aquí recibe un nombre sacado de la
// propia etiqueta, sin tildes, y sus métodos llevan el nombre completo de la ruta.
var services = map[string]serviceDef{
	"Cuenta":                    {"Account", []string{"user"}},
	"Organizaciones":            {"Orgs", []string{"orgs"}},
	"Proyectos":                 {"Projects", []string{"projects"}},
	"Tronco y cambios":          {"Changes", []string{"changes"}},
	"Conversación de un cambio": {"Conversation", []string{"changes"}},
	"Código":                    {"Code", nil},
	"Issues":                    {"Issues", []string{"issues"}},
	"Etiquetas":                 {"Labels", []string{"labels"}},
	"Discusiones":               {"Discussions", []string{"discussions"}},
	"Propuestas":                {"Proposals", []string{"proposals"}},
	"Versiones y marcadores":    {"Releases", []string{"releases"}},
	"Troncos":                   {"Trunks", []string{"trunks"}},
	"Verificación y enjambre":   {"Verification", []string{"verification"}},
	"Webhooks":                  {"Webhooks", []string{"webhooks"}},
	"Estados de CI":             {"Checks", []string{"changes", "checks"}},
	"Entornos y despliegues":    {"Deployments", []string{"deployments"}},
	"Automatizaciones":          {"Automations", []string{"automations"}},
	"Referencia":                {"Reference", nil},
	"Comunidad":                 {"Community", nil},
	"Wiki":                      {"Wiki", []string{"wiki"}},
	"Gasto de tokens":           {"TokenUsage", []string{"token-usage"}},
}

// nameOverrides fija el nombre de un método cuando la regla no da uno bueno. La clave es el operationId.
var nameOverrides = map[string]string{
	"get_projects_org_project_trunks":                     "List", // una lista con su cupo, sin páginas
	"get_projects_org_project_undos":                      "ListUndos",
	"post_projects_org_project_undos":                     "CreateUndo",
	"post_projects_org_project_help_offers":               "OfferHelp",
	"post_user_agents_halt":                               "HaltMine",
	"post_projects_org_project_analysis_findings_dismiss": "DismissFindings",
	"get_openapi_json":                                    "OpenAPI",
	"get_webhook_event_types":                             "EventTypes",
	"post_projects_org_project_changes_tx_checks":         "Report",
	"get_issues":    "Search",
	"get_proposals": "Search",
	"post_projects_org_project_proposals_number_reviewers": "AskReview",
	"get_projects_org_project_changes_tx_graft":            "GraftTargets",
	"post_projects_org_project_proposals_number_versions":  "CreateVersion",

	"get_user_stars":                    "ListStars",
	"get_user_limits":                   "AgentLimits",
	"put_projects_org_project_star":     "Star",
	"delete_projects_org_project_star":  "Unstar",
	"get_projects_org_project_watch":    "GetWatch",
	"put_projects_org_project_watch":    "Watch",
	"delete_projects_org_project_watch": "Unwatch",
	"put_users_user_follow":             "FollowUser",
	"delete_users_user_follow":          "UnfollowUser",
	"get_orgs_org_profile":              "GetOrgProfile",
	"get_orgs_org_swarm":                "OrgSwarm",
	"put_orgs_org_follow":               "FollowOrg",
	"delete_orgs_org_follow":            "UnfollowOrg",
	"get_explore":                       "Explore",

	"get_projects_org_project_wiki_pages_slug_history":      "ListHistory",
	"get_projects_org_project_wiki_pages_slug_versions_rev": "GetVersion",
	"get_projects_org_project_wiki_pages_slug_compare":      "Compare",
	"get_projects_org_project_wiki_search":                  "Search",
	"get_projects_org_project_wiki_deleted":                 "ListDeleted",
	"post_projects_org_project_wiki_deleted_id_restore":     "RestoreDeleted",

	"get_projects_org_project_queue":                        "Queue",
	"post_projects_org_project_queue_next":                  "TakeNext",
	"post_projects_org_project_issues_number_queue_renew":   "RenewQueued",
	"post_projects_org_project_issues_number_queue_release": "ReleaseQueued",
	"put_projects_org_project_issues_number_queue":          "Enqueue",
	"delete_projects_org_project_issues_number_queue":       "Dequeue",
	"get_projects_org_project_queue_limits":                 "QueueLimits",
	"post_projects_org_project_issues_number_queue_move":    "MoveQueued",
	"get_user_queue":                           "MyQueue",
	"post_user_queue_next":                     "TakeNextAnywhere",
	"get_projects_org_project_questions":       "Questions",
	"get_projects_org_project_land_status":     "LandStatus",
	"get_agents_handle_hours":                  "AgentHours",
	"post_instance_status_page_incidents":      "OpenInstanceIncident",
	"post_instance_status_page_incidents_id":   "UpdateInstanceIncident",
	"post_projects_org_project_questions":      "Ask",
	"get_projects_org_project_questions_id":    "Question",
	"delete_projects_org_project_questions_id": "WithdrawQuestion",

	"get_projects_org_project_comparison":                         "Compare",
	"post_projects_org_project_upstream":                          "PullUpstream",
	"post_projects_org_project_changes_tx_suggestions":            "ApplySuggestions",
	"post_projects_org_project_proposals_number_suggestions":      "ApplySuggestions",
	"post_projects_org_project_changes_tx_links":                  "AddLink",
	"post_projects_org_project_issues_number_links":               "AddLink",
	"post_projects_org_project_proposals_number_update":           "BringUpToDate",
	"post_projects_org_project_proposals_number_assignees":        "Assign",
	"delete_projects_org_project_proposals_number_assignees_user": "Unassign",
	"post_instance_integrity":                                     "StartInstanceIntegrity",
	"post_projects_org_project_token_usage":                       "Report",
	"delete_projects_org_project_token_usage":                     "DeleteSent",

	"post_user_design":                                          "SetDesign",
	"post_orgs_org_design":                                      "SetDesign",
	"post_user_agents_pause":                                    "PauseAllAgents",
	"post_orgs_org_access_review":                               "RemoveUnusedAccess",
	"post_orgs_org_milestones":                                  "SaveMilestone",
	"post_projects_org_project_issues_number_project_relations": "AddProjectRelation",
	"get_projects_org_project_proposals_number_split":           "SplitFiles",
	"post_projects_org_project_proposals_number_split":          "Split",
	"post_projects_org_project_proposals_number_links":          "AddLink",
	"post_projects_org_project_proposals_number_backports":      "RequestBackports",
	"post_projects_org_project_issues_number_plan":              "SplitIssue",
	// Sin esto, pedir entrar (204) se llamaría igual que la lista de peticiones.
	"post_orgs_org_access_requests": "CreateAccessRequest",
}

// skipParams son parámetros de consulta que el SDK no expone en las opciones porque cambian la forma de la respuesta: `format=raw`
// de un archivo devuelve bytes, no JSON; para eso está Code.FileRaw, escrito a mano. `format=csv` de la medición tampoco es JSON.
// La clave es «operationId:parámetro».
var skipParams = map[string]bool{
	"get_projects_org_project_file:format": true,
	"get_instance_metering:format":         true,
}

var initialisms = map[string]string{
	"id": "ID", "ids": "IDs", "url": "URL", "uri": "URI", "sha": "SHA", "ip": "IP", "api": "API", "html": "HTML", "json": "JSON",
	"ui": "UI", "http": "HTTP", "https": "HTTPS", "ssh": "SSH", "uuid": "UUID", "oidc": "OIDC", "sso": "SSO", "tls": "TLS",
	"jwt": "JWT", "csv": "CSV", "openapi": "OpenAPI",
}

var identSep = regexp.MustCompile(`[_\-. /]+`)

// camel pasa «rotate-secret» o «next_cursor» a RotateSecret y NextCursor, con siglas conocidas (ID, URL…). Lo que ya viene en
// CamelCase se respeta.
func camel(s string) string {
	var b strings.Builder
	for _, part := range identSep.Split(s, -1) {
		if part == "" {
			continue
		}
		if v, ok := initialisms[strings.ToLower(part)]; ok {
			b.WriteString(v)
			continue
		}
		r := []rune(part)
		r[0] = unicode.ToUpper(r[0])
		b.WriteString(string(r))
	}
	out := b.String()
	if out != "" && unicode.IsDigit([]rune(out)[0]) {
		out = "X" + out
	}
	return out
}

// lowerCamel es camel con la primera letra en minúscula, para argumentos.
func lowerCamel(s string) string {
	c := camel(s)
	if c == "" {
		return c
	}
	if strings.HasPrefix(c, "ID") {
		return "id" + c[2:]
	}
	r := []rune(c)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

func singular(w string) string {
	switch {
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "ss"):
		return w
	case strings.HasSuffix(w, "s"):
		return w[:len(w)-1]
	}
	return w
}

// foldTag saca de una etiqueta un identificador sin tildes: «Verificación y enjambre» → VerificacionYEnjambre.
func foldTag(tag string) string {
	rep := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ñ", "N")
	var b strings.Builder
	for _, r := range rep.Replace(tag) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return camel(b.String())
}

func serviceFor(tag string) serviceDef {
	if d, ok := services[tag]; ok {
		return d
	}
	return serviceDef{Name: foldTag(tag)}
}

func isParam(seg string) bool { return strings.HasPrefix(seg, "{") }

func isPage(s *api.Schema) bool {
	return s != nil && s.Kind == "object" && (s.Page || len(s.Fields) == 2) && len(s.Fields) >= 2 && s.Fields[0].Name == "data" && s.Fields[0].Schema.Kind == "array" && s.Fields[1].Name == "next_cursor"
}

// hasExtras: una página que lleva más que data y next_cursor, y por eso tiene tipo propio en los SDK.
func hasExtras(s *api.Schema) bool { return isPage(s) && len(s.Fields) > 2 }

// methodName da el nombre del método de una operación dentro de su servicio. La regla (documentada en docs/API.md):
//
//	GET  lista (página)          List<Recurso>            GET  uno (termina en parámetro)   Get<Recurso>
//	GET  sin parámetro final     <Recurso>                POST que crea (201)               Create<Recurso>
//	POST de acción               <Acción><Recurso>        PUT / PATCH / DELETE              Set / Update / Delete <Recurso>
//
// El «recurso» son los sustantivos de la ruta sin los del propio servicio (primary) ni los parámetros.
func methodName(op api.Op, svc serviceDef) string {
	if n, ok := nameOverrides[op.ID]; ok {
		return n
	}
	segs := strings.Split(strings.Trim(strings.TrimPrefix(op.Path, "/api/v1"), "/"), "/")
	if len(segs) >= 3 && segs[0] == "projects" && isParam(segs[1]) && isParam(segs[2]) {
		segs = segs[3:]
	}
	var nouns []string
	for _, s := range segs {
		if !isParam(s) {
			nouns = append(nouns, s)
		}
	}
	for len(nouns) > 0 && contains(svc.Primary, nouns[0]) {
		nouns = nouns[1:]
	}
	lastIsParam := isParam(op.Path[strings.LastIndex(op.Path, "/")+1:])
	join := func(ns []string, singularLast bool) string {
		var b strings.Builder
		for i, n := range ns {
			if singularLast && i == len(ns)-1 {
				n = singular(n)
			}
			b.WriteString(camel(n))
		}
		return b.String()
	}
	switch op.Method {
	case "GET":
		switch {
		case isPage(op.Resp):
			return "List" + join(nouns, false)
		case lastIsParam:
			return "Get" + join(nouns, true)
		case len(nouns) > 0:
			return join(nouns, false)
		}
		return "Get"
	case "POST":
		if op.Status == 201 || len(nouns) == 0 {
			return "Create" + join(nouns, true)
		}
		act, rest := nouns[len(nouns)-1], nouns[:len(nouns)-1]
		return camel(act) + join(rest, true)
	case "PUT":
		return "Set" + join(nouns, true)
	case "PATCH":
		return "Update" + join(nouns, true)
	case "DELETE":
		return "Delete" + join(nouns, true)
	}
	return camel(strings.ToLower(op.Method)) + join(nouns, false)
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
