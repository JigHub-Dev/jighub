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
	"PATCH /api/v1/projects/{org}/{project}/properties":                                   {"project.settings", "project.settings y ser de la organización (accounts.SetProjectProperties, la misma de la web)"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/reviewers":                  {"project.comment", "project.comment; poder unir, o ser miembro y quien la propuso"},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/reviewers/{user}":         {"project.comment", "project.comment; poder unir, ser miembro y quien la propuso, o la persona a quien se le pidió"},
	"POST /api/v1/projects/{org}/{project}/releases/generate-notes":                       {"project.land", "project.land"},
	"PUT /api/v1/orgs/{org}/boards/{number}/fields/{field}/limits":                        {"org.project.create", "org.project.create"},
	"PUT /api/v1/projects/{org}/{project}/release-watch":                                  {"project.comment", "sesión y ser persona, leyendo el proyecto"},
	"PUT /api/v1/projects/{org}/{project}/path-watch":                                     {"project.comment", "sesión y ser persona, leyendo el proyecto"},
	"POST /api/v1/projects/{org}/{project}/security-reports":                              {"project.security_reports", "project.comment y ser persona"},
	"POST /api/v1/projects/{org}/{project}/security-reports/{id}/messages":                {"project.security_reports", "project.comment y ser persona"},
	"POST /api/v1/projects/{org}/{project}/security-reports/{id}/state":                   {"project.security_reports", "project.settings; en la API, además, quien mantiene (internal/secreports)"},
	"POST /api/v1/projects/{org}/{project}/security-reports/{id}/publish":                 {"project.security_reports", "project.settings; en la API, además, quien mantiene (internal/secreports)"},
	"POST /api/v1/projects/{org}/{project}/security-reports/{id}/withdraw":                {"project.security_reports", "project.settings; en la API, además, quien mantiene (internal/secreports)"},
	"DELETE /api/v1/projects/{org}/{project}/security-reports/{id}":                       {"project.security_reports", "project.settings; en la API, además, quien mantiene (internal/secreports)"},
	"POST /api/v1/orgs/{org}/webhooks":                                                    {"org.webhooks", "org.settings (dueño, con sesión)"},
	"POST /api/v1/orgs/{org}/webhooks/template-preview":                                   {"org.webhooks", "org.settings; no guarda ni envía"},
	"PATCH /api/v1/orgs/{org}/webhooks/{id}":                                              {"org.webhooks", "org.settings"},
	"DELETE /api/v1/orgs/{org}/webhooks/{id}":                                             {"org.webhooks", "org.settings"},
	"POST /api/v1/orgs/{org}/webhooks/{id}/rotate-secret":                                 {"org.webhooks", "org.settings"},
	"POST /api/v1/orgs/{org}/webhooks/{id}/ping":                                          {"org.webhooks", "org.settings"},
	"POST /api/v1/orgs/{org}/webhooks/{id}/deliveries/{delivery}/redeliver":               {"org.webhooks", "org.settings"},
	"POST /api/v1/orgs/{org}/settings-copy":                                               {"project.settings", "project.settings en cada proyecto de destino, y ser de la organización"},
	"POST /api/v1/orgs/{org}/projects/from-template":                                      {"org.project.create", "org.project.create y leer la plantilla"},
	"POST /api/v1/orgs/{org}/projects/empty":                                              {"project.create", "org.project.create; publicar, además confirmar identidad (por la API no se publica)"},
	"PUT /api/v1/projects/{org}/{project}/template":                                       {"project.settings", "project.settings"},
	"DELETE /api/v1/projects/{org}/{project}/template":                                    {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/push-mirror/retry":                             {"project.settings", "project.settings; reanudar uno parado, con la identidad confirmada"},
	"DELETE /api/v1/projects/{org}/{project}/push-mirror":                                 {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/issue-filters":                                 {"project.read", "project.read; compartido, además project.land"},
	"PATCH /api/v1/projects/{org}/{project}/issue-filters/{id}":                           {"project.read", "el propio, project.read; compartido, project.land"},
	"DELETE /api/v1/projects/{org}/{project}/issue-filters/{id}":                          {"project.read", "el propio, project.read; compartido, project.land"},
	"PUT /api/v1/projects/{org}/{project}/issue-filters/{id}/alert":                       {"project.read", "project.read; el aviso es de quien llama"},
	"DELETE /api/v1/projects/{org}/{project}/issue-filters/{id}/alert":                    {"project.read", "project.read; el aviso es de quien llama"},
	"DELETE /api/v1/orgs/{org}/boards/{number}/fields/{field}":                            {"org.project.create", "org.project.create"},
	"DELETE /api/v1/projects/{org}/{project}/automations/{id}":                            {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/recurring-issues":                              {"project.settings", "project.settings y project.comment; con etiquetas, responsables o tipo, project.land"},
	"PATCH /api/v1/projects/{org}/{project}/recurring-issues/{id}":                        {"project.settings", "project.settings y project.comment; con etiquetas, responsables o tipo, project.land"},
	"DELETE /api/v1/projects/{org}/{project}/recurring-issues/{id}":                       {"project.settings", "project.settings"},
	"PATCH /api/v1/projects/{org}/{project}/automations/{id}":                             {"project.settings", "project.settings; asignar: project.land; mover y archivar: org.project.create"},
	"POST /api/v1/projects/{org}/{project}/automations":                                   {"project.settings", "project.settings; asignar: project.land; mover y archivar: org.project.create"},
	"DELETE /api/v1/orgs/{org}/boards/{number}/my-views/{id}":                             {"org.read", "leer el tablero siendo persona (boards.Access.CanKeepViews); solo la propia"},
	"PATCH /api/v1/orgs/{org}/boards/{number}/my-views/{id}":                              {"org.read", "leer el tablero siendo persona (boards.Access.CanKeepViews); solo la propia"},
	"POST /api/v1/orgs/{org}/boards/{number}/my-views":                                    {"org.read", "leer el tablero siendo persona (boards.Access.CanKeepViews)"},
	"PUT /api/v1/orgs/{org}/boards/{number}/default-view":                                 {"org.read", "leer el tablero siendo persona (boards.Access.CanKeepViews)"},
	"DELETE /api/v1/orgs/{org}/boards/{number}/items/{item}":                              {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"DELETE /api/v1/fragments/{key}":                                                      {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"DELETE /api/v1/fragments/{key}/comments/{id}":                                        {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"PATCH /api/v1/fragments/{key}":                                                       {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"PUT /api/v1/user/topics/{topic}":                                                     {"user.community", "sesión; sus temas"},
	"DELETE /api/v1/user/topics/{topic}":                                                  {"user.community", "sesión; sus temas"},
	"PUT /api/v1/user/notifications/{id}":                                                 {"user.notifications", "sesión; sus avisos"},
	"POST /api/v1/fragments":                                                              {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"POST /api/v1/fragments/{key}/comments":                                               {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"POST /api/v1/fragments/{key}/copy":                                                   {"user.snippets", "sesión; su fragmento o uno que ve (internal/fragmentos)"},
	"DELETE /api/v1/orgs/{org}/follow":                                                    {"user.community", "sesión; la cuenta u organización se ve"},
	"DELETE /api/v1/projects/{org}/{project}/autolinks/{id}":                              {"project.settings", "project.settings"},
	"PATCH /api/v1/projects/{org}/{project}/autolinks/{id}":                               {"project.settings", "project.settings"},
	"DELETE /api/v1/projects/{org}/{project}/changes/{tx}/labels/{label}":                 {"project.land", "project.land"},
	"PATCH /api/v1/projects/{org}/{project}/discussions/{number}":                         {"project.comment", "project.comment; quien la abrió o modera"},
	"POST /api/v1/projects/{org}/{project}/discussions":                                   {"project.comment", "project.comment; pasa por moderación y cupo"},
	"POST /api/v1/projects/{org}/{project}/discussions/{number}/comments":                 {"project.comment", "project.comment; pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/discussions/{number}/vote":                   {"project.comment", "project.comment; poner pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/discussions/{number}/subscription":           {"project.read", "project.read"},
	"PUT /api/v1/projects/{org}/{project}/discussions/{number}/subscription":              {"project.read", "project.read"},
	"DELETE /api/v1/projects/{org}/{project}/discussions/{number}/labels/{label}":         {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/discussions/{number}/labels/{label}":            {"project.land", "project.land"},
	"DELETE /api/v1/projects/{org}/{project}/issues/{number}/reactions":                   {"project.comment", "project.comment; poner pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/issues/{number}/subscription":                {"project.read", "project.read"},
	"DELETE /api/v1/projects/{org}/{project}/labels/{label}":                              {"project.settings", "project.settings; las de la organización además org.settings"},
	"PUT /api/v1/projects/{org}/{project}/release-note-settings":                          {"project.settings", "project.settings; archivado rechaza"},
	"PUT /api/v1/projects/{org}/{project}/protected-markers":                              {"project.settings", "project.settings; archivado rechaza"},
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
	"POST /api/v1/orgs/{org}/boards/{number}/copy":                                        {"org.project.create", "org.project.create y leer el tablero; issues: solo de proyectos legibles"},
	"POST /api/v1/orgs/{org}/boards/{number}/fields":                                      {"org.project.create", "org.project.create"},
	"POST /api/v1/orgs/{org}/boards/{number}/items":                                       {"org.project.create", "org.project.create"},
	"POST /api/v1/orgs/{org}/boards/{number}/items/bulk":                                  {"org.project.create", "org.project.create y leer el proyecto del ítem; lo que toca el issue, además project.land"},
	"POST /api/v1/orgs/{org}/projects":                                                    {"org.project.create", "administración de la instalación y org.project.create"},
	"POST /api/v1/projects/{org}/{project}/approvals/{id}/approve":                        {"project.approve", "project.approve, mismo servicio"},
	"POST /api/v1/projects/{org}/{project}/approvals/{id}/reject":                         {"project.approve", "project.approve, mismo servicio"},
	"PUT /api/v1/projects/{org}/{project}/secrets/settings":                               {"project.settings", "project.settings"},
	"PUT /api/v1/projects/{org}/{project}/secrets/{id}/state":                             {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/checks":                           {"project.checks", "sin ruta web: lo escribe quien verifica"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/comments":                         {"project.comment", "project.comment, sin bloqueo"},
	"PATCH /api/v1/projects/{org}/{project}/changes/{tx}/comments/{id}":                   {"project.comment", "project.comment, sin bloqueo, y solo el comentario propio"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/graft":                            {"project.land", "project.propose en la ruta (la API pide más)"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/revert":                           {"project.land", "project.propose en la ruta (la API pide más)"},
	"POST /api/v1/projects/{org}/{project}/reverts":                                       {"project.land", "project.propose en la ruta (la API pide más)"},
	"POST /api/v1/projects/{org}/{project}/commits":                                       {"project.propose", "editar y subir: project.propose; sin propuesta solo con project.land y sin revisión exigida; bloqueos y archivado rechazan"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/reviews":                          {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/deployments":                                   {"project.deploy", "project.deploy; en un entorno de personas elegidas, solo ellas"},
	"POST /api/v1/projects/{org}/{project}/deployments/{id}/approve":                      {"project.approve", "project.approve, mismo servicio"},
	"POST /api/v1/projects/{org}/{project}/deployments/{id}/reject":                       {"project.approve", "project.approve, mismo servicio"},
	"POST /api/v1/projects/{org}/{project}/deployments/{id}/status":                       {"project.deploy", "project.deploy (cancelar, también project.settings)"},
	"POST /api/v1/projects/{org}/{project}/discussions/{number}/vote":                     {"project.comment", "project.comment; poner pasa por moderación"},
	"POST /api/v1/projects/{org}/{project}/issues":                                        {"project.comment", "project.comment, sin bloqueo; con plantilla si se exige"},
	"POST /api/v1/projects/{org}/{project}/issue-images":                                  {"project.comment", "project.comment, sin bloqueo; solo con JIGHUB_ISSUE_IMAGES"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/comments":                      {"project.comment", "project.comment, sin bloqueo"},
	"PATCH /api/v1/projects/{org}/{project}/issues/{number}/comments/{id}":                {"project.comment", "project.comment, sin bloqueo, y solo el comentario propio"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/tasks/{task}/sub-issue":        {"project.comment", "project.comment; quien lo abrió o project.land, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/reactions":                     {"project.comment", "project.comment; poner pasa por moderación"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/transfer":                      {"project.land", "project.land en origen y destino"},
	"POST /api/v1/projects/{org}/{project}/freezes":                                       {"project.settings", "project.settings y ser una persona"},
	"DELETE /api/v1/projects/{org}/{project}/freezes/{id}":                                {"project.settings", "project.settings y ser una persona"},
	"POST /api/v1/projects/{org}/{project}/autolinks":                                     {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/labels/defaults":                               {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/labels/{label}/merge":                          {"project.settings", "project.settings"},
	"POST /api/v1/projects/{org}/{project}/labels":                                        {"project.settings", "project.settings; las de la organización además org.settings"},
	"POST /api/v1/projects/{org}/{project}/markers":                                       {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/markers/{name}/move":                           {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/milestones":                                    {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/proposals":                                     {"project.propose", "project.propose, sin bloqueo"},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/auto-merge":               {"project.propose", "quien la pidió, quien la propuso o quien puede unir; sin bloqueo"},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/subscription":             {"project.read", "project.read"},
	"PUT /api/v1/projects/{org}/{project}/proposals/{number}/subscription":                {"project.read", "project.read"},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/labels/{label}":           {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/auto-merge":                 {"project.land", "project.land y la versión vista; se vuelve a comprobar al unir"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/close":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/comments":                   {"project.comment", "project.comment, sin bloqueo ni conversación cerrada"},
	"PATCH /api/v1/projects/{org}/{project}/proposals/{number}/comments/{id}":             {"project.comment", "project.comment, sin bloqueo ni conversación cerrada, y solo el comentario propio"},
	"PUT /api/v1/projects/{org}/{project}/proposals/{number}/comments/{id}/resolved":      {"project.comment", "project.comment, sin bloqueo ni conversación cerrada; un agente, solo su hilo"},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/comments/{id}/resolved":   {"project.comment", "project.comment, sin bloqueo ni conversación cerrada; un agente, solo su hilo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/draft":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/merge":                      {"project.land", "project.land y la versión vista"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/ready":                      {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/reopen":                     {"project.propose", "project.propose, sin bloqueo de proyecto ni de organización"},
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/versions":                   {"project.propose", "project.propose, poder editar la propuesta, sin bloqueo"},
	"POST /api/v1/projects/{org}/{project}/releases":                                      {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/discussion":                     {"project.settings", "project.settings y ser persona; discusiones encendidas; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/reactions":                      {"project.comment", "project.comment; poner pasa por moderación"},
	"DELETE /api/v1/projects/{org}/{project}/releases/{tag}/reactions":                    {"project.comment", "project.comment; poner pasa por moderación"},
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/assets/{name}":                  {"project.land", "project.land; archivado rechaza"},
	"DELETE /api/v1/projects/{org}/{project}/releases/{tag}/assets/{name}":                {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/publish":                        {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/dependencies/alerts/{id}/dismiss":              {"project.settings", "project.settings (maintainer)"},
	"POST /api/v1/projects/{org}/{project}/dependencies/alerts/{id}/reopen":               {"project.settings", "project.settings (maintainer)"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/sarif":                   {"project.checks", "project.checks; la web no envía, solo la API"},
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/coverage":                {"project.checks", "project.checks; la web no envía, solo la API"},
	"DELETE /api/v1/projects/{org}/{project}/analysis/reports/{id}":                       {"project.settings", "project.settings (maintainer)"},
	"POST /api/v1/projects/{org}/{project}/analysis/findings/{id}/dismiss":                {"project.settings", "project.settings (maintainer)"},
	"POST /api/v1/projects/{org}/{project}/analysis/findings/{id}/reopen":                 {"project.settings", "project.settings (maintainer)"},
	"PUT /api/v1/projects/{org}/{project}/analysis/settings":                              {"project.settings", "project.settings (maintainer)"},
	"POST /api/v1/projects/{org}/{project}/reviews/{id}/resolve":                          {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/trunks":                                        {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/trunks/{name}/close":                           {"project.land", "project.land; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks":                                      {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/template-preview":                     {"project.settings", "project.settings; no guarda ni envía; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/deliveries/{delivery}/redeliver": {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/ping":                            {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/webhooks/{id}/rotate-secret":                   {"project.settings", "project.settings; archivado rechaza"},
	"POST /api/v1/user/saved-replies":                                                     {"user.saved_replies", "user.saved_replies (una persona)"},
	"POST /api/v1/projects/{org}/{project}/queue/next":                                    {"project.comment", "no está en la web: la toma un agente"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/queue/renew":                   {"project.comment", "no está en la web: renueva quien lo tomó"},
	"POST /api/v1/projects/{org}/{project}/issues/{number}/queue/release":                 {"project.comment", "project.land, o responder por quien lo tiene"},
	"PUT /api/v1/projects/{org}/{project}/issues/{number}/queue":                          {"project.land", "project.land"},
	"DELETE /api/v1/projects/{org}/{project}/issues/{number}/queue":                       {"project.land", "project.land"},
	"POST /api/v1/projects/{org}/{project}/questions":                                     {"project.comment", "no está en la web: pregunta un agente"},
	"DELETE /api/v1/projects/{org}/{project}/questions/{id}":                              {"project.comment", "no está en la web: la retira quien la hizo"},
	"PUT /api/v1/orgs/{org}/boards/{number}/items/{item}/position":                        {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"PUT /api/v1/orgs/{org}/boards/{number}/items/{item}/values/{field}":                  {"org.project.create", "org.project.create y leer el proyecto del ítem"},
	"PUT /api/v1/orgs/{org}/follow":                                                       {"user.community", "sesión; la cuenta u organización se ve"},
	"PUT /api/v1/projects/{org}/{project}/changes/{tx}/description":                       {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/changes/{tx}/labels/{label}":                    {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/proposals/{number}/labels/{label}":              {"project.land", "project.land"},
	"PUT /api/v1/projects/{org}/{project}/issues/{number}/subscription":                   {"project.read", "project.read"},
	"DELETE /api/v1/projects/{org}/{project}/site":                                        {"project.settings", "project.settings; apagar el sitio vale archivado"},
	"PUT /api/v1/projects/{org}/{project}/site":                                           {"project.settings", "project.settings y ser persona; encender es solo de la web"},
	"PUT /api/v1/projects/{org}/{project}/star":                                           {"user.community", "project.read; destacar pasa por moderación"},
	"PUT /api/v1/projects/{org}/{project}/watch":                                          {"user.community", "project.read; solo personas"},
	"POST /api/v1/projects/{org}/{project}/issue-exports":                                 {"issues.export", "project.settings y ser persona; identidad confirmada (al crear el token); vale archivado"},
	"POST /api/v1/projects/{org}/{project}/issue-imports":                                 {"issues.import", "project.settings y ser persona; identidad confirmada (al crear el token); archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/issue-imports/{id}/confirm":                    {"issues.import", "project.settings, ser persona y quien lo subió; archivado rechaza"},
	"DELETE /api/v1/projects/{org}/{project}/issue-imports/{id}":                          {"issues.import", "project.settings y ser persona; archivado rechaza"},
	"PUT /api/v1/users/{user}/follow":                                                     {"user.community", "sesión; la cuenta u organización se ve"},
	"PATCH /api/v1/projects/{org}/{project}/packages/{format}/{name}":                     {"project.settings", "project.settings, package.publish y quien mantiene"},
	"DELETE /api/v1/projects/{org}/{project}/packages/{format}/{name}/versions/{version}": {"package.publish", "package.publish y quien mantiene"},
	"PUT /api/v1/projects/{org}/{project}/packages/{format}/{name}/tags/{label}":          {"package.publish", "package.publish; archivado y cerrado rechazan"},
	"DELETE /api/v1/projects/{org}/{project}/packages/{format}/{name}/tags/{label}":       {"package.publish", "package.publish; archivado y cerrado rechazan"},
	"DELETE /api/v1/projects/{org}/{project}/wiki/images/{id}":                            {"project.land", "sin archivar; quien la subió y aún puede editar (project.wiki), o quien mantiene"},
	"DELETE /api/v1/projects/{org}/{project}/wiki/pages/{slug}":                           {"project.land", "project.wiki (contribuidor, o quien mantiene si así se ajusta); sin bloqueo; archivado rechaza; la versión vista"},
	"PATCH /api/v1/projects/{org}/{project}/wiki/pages/{slug}":                            {"project.land", "project.wiki (contribuidor, o quien mantiene si así se ajusta); sin bloqueo; archivado rechaza; la versión vista"},
	"POST /api/v1/projects/{org}/{project}/wiki/images":                                   {"project.land", "project.wiki (contribuidor, o quien mantiene si así se ajusta); sin bloqueo; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/wiki/pages":                                    {"project.land", "project.wiki (contribuidor, o quien mantiene si así se ajusta); sin bloqueo; archivado rechaza"},
	"POST /api/v1/projects/{org}/{project}/wiki/pages/{slug}/restore":                     {"project.land", "project.wiki (contribuidor, o quien mantiene si así se ajusta); sin bloqueo; archivado rechaza; la versión vista"},
}

func TestCadaEscrituraDeclaraSuPermiso(t *testing.T) {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"}) // registrar rutas no toca la base de datos
	a.SetIssues(api.IssueTools{})
	a.SetTools(api.Tools{})
	a.SetProposals(api.ProposalTools{})
	a.SetReleases(api.ReleaseTools{})
	a.SetPackages(api.PackageTools{})
	a.SetBoards(api.BoardTools{})
	a.SetAutomations(api.AutomationTools{})
	a.SetChecks(api.CheckTools{})
	a.SetSecrets(nil)
	a.SetCommunity(api.CommunityTools{})
	a.SetWiki(api.WikiTools{})
	a.SetDeployments(api.DeploymentTools{})
	a.SetSites(api.SiteTools{})
	a.SetIssueFiles(api.IssueFileTools{})
	a.SetIssueImages(api.IssueImageTools{})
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
