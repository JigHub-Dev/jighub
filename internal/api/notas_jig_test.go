package api_test

import "testing"

func TestChangeJigNotes(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		out, code := jigHandler(op, args)
		if m, ok := out.(map[string]any); ok && op == "show" {
			m["post_notes"] = []any{map[string]any{"id": "n1", "kind": "review-concern", "agent": "bea", "text": "ojo con esto", "person": map[string]any{"id": "bea@ejemplo.test"}}}
		}
		return out, code
	})
	code, o, _, _ := f.get("/api/v1/projects/acme/abierto/changes/1", "")
	notes, _ := o["jig_notes"].([]any)
	if code != 200 || len(notes) != 1 || notes[0].(map[string]any)["text"] != "ojo con esto" {
		t.Fatalf("%d %v", code, o)
	}
}
