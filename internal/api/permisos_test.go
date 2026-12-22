package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
)

// Cada ruta que escribe, con el permiso que pide el token (`api`) y lo que pide la web para la misma operación (`web`). Una
// ruta nueva no pasa hasta que aparezca aquí con las dos columnas, y la API no puede pedir MENOS que la web (rol, sobre qué
// recurso, bloqueos, lo heredado de la organización). `user.*` es sobre la persona, `org.*` sobre la organización y
// `project.*` sobre el proyecto de la ruta. Las herramientas de /mcp llaman a estas rutas (mcpsrv/permisos_test.go).
var escrituras = map[string]struct{ api, web string }{
	"DELETE /api/v1/orgs/{org}/boards/{number}/fields/{field}":                            {"org.project.create", "org.project.create"},
	"DELETE /api/v1/orgs/{org}/boards/{number}/items/{item}":                              {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"DELETE /api/v1/orgs/{org}/follow":                                                    {"user.community", "sesión; la cuenta u organización se ve"},
	"DELETE /api/v1/projects/{org}/{project}/changes/{tx}/labels/{label}":                 {"project.land", "project.land"},
	"DELETE /api/v1/projects/{org}/{project}/discussions/{number}/vote":                   {"project.comment", "project.comment; poner pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/issues/{number}/reactions":                   {"project.comment", "project.comment; poner pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/issues/{number}/subscription":                {"project.read", "project.read"},
	"DELETE /api/v1/projects/{org}/{project}/labels/{label}":                              {"project.settings", "project.settings; las de la organización además org.settings"},
	"DELETE /api/v1/projects/{org}/{project}/markers/{name}":                              {"project.land", "project.land; archivado rechaza"},
	"DELETE /api/v1/projects/{org}/{project}/milestones/{id}":                             {"project.land", "project.land"},
	"DELETE /api/v1/projects/{org}/{project}/releases/{tag}":                              {"project.land", "project.land; archivado rechaza"},
	"DELETE /api/v1/projects/{org}/{project}/star":                                        {"user.community", "project.read; destacar pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/watch":                                       {"user.community", "project.read; solo personas"},
	"DELETE /api/v1/projects/{org}/{project}/webhooks/{id}":                               {"project.settings", "project.settings; archivado rechaza"},
	"DELETE /api/v1/user/saved-replies/{id}":                                              {"user.saved_replies", "user.saved_replies (una persona)"},
	"DELETE /api/v1/users/{user}/follow":                                                  {"user.community", "sesión; la cuenta u organización se ve"},
	"PATCH /api/v1/orgs/{org}/boards/{number}":                                            {"org.project.create", "org.project.create; publicar: org.settings (dueño) y confirmar identidad"},
	"PATCH /api/v1/projects/{org}/{project}":                                              {"project.settings", "project.settings"},
	"PATCH /api/v1/projects/{org}/{project}/issues/{number}":                              {"project.comment", "título, texto y estado: autor o project.land, sin bloqueo; el resto project.land"},
	"PATCH /api/v1/projects/{org}/{project}/labels/{label}":                               {"project.settings", "project.settings; las de la organización además org.settings"},
	"PATCH /api/v1/projects/{org}/{project}/milestones/{id}":                              {"project.land", "project.land"},
	"PATCH /api/v1/projects/{org}/{project}/releases/{tag}":                               {"project.land", "project.land; archivado rechaza"},
	"PATCH /api/v1/projects/{org}/{project}/webhooks/{id}":                                {"project.settings", "project.settings; archivado rechaza"},
	"PATCH /api/v1/user/saved-replies/{id}":                                               {"user.saved_replies", "user.saved_replies (una persona)"},
	"PATCH /api/v1/projects/{org}/{project}/proposals/{number}":                           {"project.comment", "project.comment, poder editar la propuesta, sin bloqueo ni conversación cerrada"},
	"POST /api/v1/orgs/{org}/boards":                                                      {"org.project.create", "org.project.create; publicar: org.settings (dueño) y confirmar identidad"},
	"POST /api/v1/orgs/{org}/boards/{number}/fields":                                      {"org.project.create", "org.project.create"},
	"POST /api/v1/orgs/{org}/boards/{number}/items":                                       {"org.project.create", "org.project.create"},
	"POST /api/v1/orgs/{org}/projects":                                                    {"org.project.create", "administración de la instalación y org.project.create"},
	"POST /api/v1/projects/{org}/{project}/approvals/{id}/approve":                        {"project.approve", "project.approve, mismo servicio"},
	"POST /api/v1/projects/{org}/{project}/approvals/{id}/reject":                         {"project.approve", "project.approve, mismo servicio"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/checks":                           {"project.checks", "sin ruta web: lo escribe quien verifica"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/comments":                         {"project.comment", "project.comment, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/revert":                           {"project.land", "project.propose en la ruta (la API pide más)"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/reviews":                          {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/discussions/{number}/vote":                     {"project.comment", "project.comment; poner pasa por moderación"},
	"POST /api/v1/projects/{org}/{project}/issues":                                        {"project.comment", "project.comment, sin bloqueo; con plantilla si se exige"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/comments":                      {"project.comment", "project.comment, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/reactions":                     {"project.comment", "project.comment; poner pasa por moderación"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/transfer":                      {"project.land", "project.land en origen y destino"},
	"POST /api/v1/projects/{org}/{project}/labels":                                        {"project.settings", "project.settings; las de la organización además org.settings"},
	"POST /api/v1/projects/{org}/{project}/markers":                                       {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/markers/{name}/move":                           {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/milestones":                                    {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/proposals":                                     {"project.propose", "project.propose, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/close":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/comments":                   {"project.comment", "project.comment, sin bloqueo ni conversación cerrada"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/draft":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/merge":                      {"project.land", "project.land y la versión vista"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/ready":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/reopen":                     {"project.propose", "project.propose, sin bloqueo de proyecto ni de organización"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/versions":                   {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/releases":                                      {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/publish":                        {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/reviews/{id}/resolve":                          {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/trunks":                                        {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/trunks/{name}/close":                           {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks":                                      {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/deliveries/{delivery}/redeliver": {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/ping":                            {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/rotate-secret":                   {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/user/saved-replies":                                                     {"user.saved_replies", "user.saved_replies (una persona)"},
	"PUT /api/v1/orgs/{org}/boards/{number}/items/{item}/position":                        {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"PUT /api/v1/orgs/{org}/boards/{number}/items/{item}/values/{field}":                  {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"PUT /api/v1/orgs/{org}/follow":                                                       {"user.community", "sesión; la cuenta u organización se ve"},
	"PUT /api/v1/projects/{org}/{project}/changes/{tx}/description":                       {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/changes/{tx}/labels/{label}":                    {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/issues/{number}/subscription":                   {"project.read", "project.read"},
	"PUT /api/v1/projects/{org}/{project}/star":                                           {"user.community", "project.read; destacar pasa por moderación"},
	"PUT /api/v1/projects/{org}/{project}/watch":                                          {"user.community", "project.read; solo personas"},
	"PUT /api/v1/users/{user}/follow":                                                     {"user.community", "sesión; la cuenta u organización se ve"},
}

func TestCadaEscrituraDeclaraSuPermiso(t *testing.T) {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"}) // registrar rutas no toca la base de datos
	a.SetIssues(api.IssueTools{})
	a.SetTools(api.Tools{})
	a.SetProposals(api.ProposalTools{})
	a.SetReleases(api.ReleaseTools{})
	a.SetBoards(api.BoardTools{})
	a.SetChecks(api.CheckTools{})
	a.SetCommunity(api.CommunityTools{})
	req := httptest.NewRequest("GET", "/api/v1/openapi.json", nil)
	req.RemoteAddr = "198.51.100.8:1"
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	var doc struct {
		Paths map[string]map[string]map[string]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}

	left := map[string]bool{}
	for route := range escrituras {
		left[route] = true
	}
	for _, route := range a.Routes() {
		method, path, found := strings.Cut(route, " ")
		if !found || method == "GET" {
			continue
		}
		delete(left, route)
		perm, _ := doc.Paths[path][strings.ToLower(method)]["x-required-permission"].(string)
		want, known := escrituras[route]
		switch {
		case !known:
			t.Errorf("%s escribe y no está en la tabla de permisos", route)
		case perm == "" || perm != want.api:
			t.Errorf("%s declara %q; la tabla dice %q", route, perm, want.api)
		case want.web == "":
			t.Errorf("%s no dice qué pide la web", route)
		}
	}
	for route := range left {
		t.Errorf("%s está en la tabla y ya no existe", route)
	}
}
