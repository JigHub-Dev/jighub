package mcpsrv

import (
	"strings"
	"testing"
)

// retiraLoPropio llaman a un DELETE sin ser destructivas: quitan una marca, un voto, una etiqueta o una petición pendiente
// (o cancelan un borrado programado), y se vuelve a poner por la misma vía.
var retiraLoPropio = map[string]bool{
	"answer_review": true, "backport_proposal": true, "claim_task": true, "decline_review": true, "follow_account": true,
	"follow_topic": true, "freeze_pass_request": true, "label_discussion": true, "mark_format_only": true,
	"my_code_watches": true, "offer_help": true, "path_intent": true, "pin_comment": true, "queue_update": true,
	"react": true, "react_release": true, "remind_me": true, "request_summary": true, "resolve_thread": true,
	"review_proposal": true, "save_for_later": true, "scheduled_deletion": true, "set_change_labels": true,
	"set_project_template": true, "set_proposal_assignees": true, "set_proposal_dependencies": true,
	"set_proposal_labels": true, "set_proposal_reviewers": true, "set_subscription": true, "star_project": true,
	"update_incident": true, "watch_code": true, "watch_project": true, "wiki_pin": true, "withdraw_question": true,
	"withdraw_review_request": true,
}

// repetirTieneEfecto solo escriben con PUT o DELETE, pero repetirlas cambia algo: corren un plazo o mueven otro puesto.
var repetirTieneEfecto = map[string]bool{"claim_task": true, "order_milestone": true, "remind_me": true, "snooze_waiting": true}

// Las anotaciones salen de las rutas que cada herramienta declara en la tabla de permisos_test.go, que ya exige que una de
// solo lectura no escriba (TestCadaHerramientaDeclaraLoQueEscribe). La excepción es wait_for con doing o stuck, que manda la
// línea de avance salvo en ?readonly=1.
func TestAnotacionesSegunLasRutas(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range allTools(t) {
		name, a := tool.Name, tool.Annotations
		seen[name] = true
		writes := herramientas[name].escribe
		deletes, fixed, adds := false, len(writes) > 0, false
		for _, route := range writes {
			method, _, _ := strings.Cut(route, " ")
			deletes = deletes || method == "DELETE"
			fixed = fixed && (method == "PUT" || method == "DELETE")
			adds = adds || method == "POST" || method == "PATCH"
		}
		if deletes && !destructiveTools[name] && !retiraLoPropio[name] {
			t.Errorf("%s borra (%v): va en destructiveTools (conjuntos.go) o, si solo retira lo propio, en retiraLoPropio", name, writes)
		}
		if fixed && !a.IdempotentHint && !repetirTieneEfecto[name] {
			t.Errorf("%s solo escribe con PUT o DELETE: va en idempotentTools (conjuntos.go) o en repetirTieneEfecto", name)
		}
		if a.IdempotentHint && (a.ReadOnlyHint || adds || repetirTieneEfecto[name]) {
			t.Errorf("%s no va en idempotentTools: %v", name, writes)
		}
		if a.OpenWorldHint == nil || *a.OpenWorldHint != openWorldTools[name] {
			t.Errorf("%s: OpenWorldHint no es el de openWorldTools", name)
		}
	}
	for _, list := range []map[string]bool{idempotentTools, openWorldTools, retiraLoPropio, repetirTieneEfecto} {
		for name := range list {
			if !seen[name] {
				t.Errorf("las anotaciones nombran %s, que no está registrada", name)
			}
		}
	}
	for name := range retiraLoPropio {
		if destructiveTools[name] {
			t.Errorf("%s está en retiraLoPropio y en destructiveTools", name)
		}
	}
}
