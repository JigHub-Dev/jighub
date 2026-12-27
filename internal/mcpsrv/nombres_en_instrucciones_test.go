package mcpsrv

import (
	"regexp"
	"strings"
	"testing"
)

// Las instrucciones y los prompts solo nombran herramientas que existen: un agente nuevo las llama tal como las lee.
func TestInstruccionesYPromptsNombranHerramientasQueExisten(t *testing.T) {
	all := toolNames(t, filteredClient(t, filterServer(t), ""))
	texts := []string{instructions, saidOnceRules}
	for _, p := range prompts {
		texts = append(texts, p.text("acme/web"))
	}
	text := strings.Join(texts, "\n")
	// Lo que lleva guion bajo y no es una herramienta: son campos.
	fields := map[string]bool{"blocked_by": true, "confirm_private": true, "if_no_answer": true, "max_size": true, "thread_id": true,
		"response_from": true, "text_from": true, "idempotency_key": true}
	for _, name := range regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`).FindAllString(text, -1) {
		if !fields[name] && all[name] == nil {
			t.Errorf("se nombra %s, que no es una herramienta", name)
		}
	}
	// Las de una sola palabra no las ve la expresión.
	for _, name := range []string{"comment", "contributing", "incidents"} {
		if all[name] == nil {
			t.Errorf("se nombra %s, que no es una herramienta", name)
		}
	}
	// Lo que hace falta para empezar y para cuando algo se lo impide.
	for _, name := range []string{"my_status", "my_work", "get_project", "what_can_i_do", "list_agent_notes", "save_agent_note", "take_issue",
		"queue_update", "ask_question", "ack_errand", "wait_for", "create_plan", "plan_progress", "if_no_answer", "for=turn"} {
		if !strings.Contains(instructions, name) {
			t.Errorf("las instrucciones no nombran %s", name)
		}
	}
}
