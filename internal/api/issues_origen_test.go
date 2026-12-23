package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Un issue que parte de otro o de un comentario: lo que se copia, lo que no, y de dónde no se puede citar.
func TestAbrirUnIssueDesdeOtroODesdeUnComentario(t *testing.T) {
	f, _ := conImportador(t)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	const issues = "/api/v1/projects/acme/cerrado/issues"

	if code, obj, _ := f.send("POST", issues, tok, `{"title":"Uno","body":"el texto de uno","kind":"idea"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", issues, tok, `{"copy_of":1}`)
	if code != 201 || obj["title"] != "Uno" || obj["kind"] != "idea" {
		t.Fatalf("copiar: %d %v", code, obj)
	}
	_, obj, _, _ = f.get(issues+"/2", tok)
	if body, _ := obj["body"].(string); !strings.Contains(body, "el texto de uno") || !strings.Contains(body, "Copia de #1.") {
		t.Fatalf("cuerpo de la copia: %q", body)
	}
	if code, obj, _ := f.send("POST", issues, tok, `{"copy_of":99}`); code != 422 {
		t.Fatalf("copiar lo que no hay: %d %v", code, obj)
	}

	if code, obj, _ := f.send("POST", issues+"/1/comments", tok, `{"body":"habría que mirar esto"}`); code != 201 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	_, obj, _, _ = f.get(issues+"/1", tok)
	id := obj["thread"].([]any)[0].(map[string]any)["id"].(string)
	code, obj, _ = f.send("POST", issues, tok, fmt.Sprintf(`{"title":"Aparte","from_comment":%q,"body":"más contexto"}`, id))
	if code != 201 {
		t.Fatalf("desde un comentario: %d %v", code, obj)
	}
	_, obj, _, _ = f.get(issues+"/3", tok)
	body, _ := obj["body"].(string)
	if !strings.HasPrefix(body, "> habría que mirar esto") || !strings.Contains(body, "#c-"+id) || !strings.Contains(body, "más contexto") {
		t.Fatalf("cuerpo citado: %q", body)
	}

	// De un proyecto no se cita en otro, ni lo borrado.
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", tok, fmt.Sprintf(`{"title":"Fuga","from_comment":%q}`, id)); code != 422 || errCode(obj) != "not_citable" {
		t.Fatalf("citar en otro proyecto: %d %v", code, obj)
	}
	f.send("DELETE", issues+"/1/comments/"+id, tok, "")
	if code, obj, _ := f.send("POST", issues, tok, fmt.Sprintf(`{"title":"Borrado","from_comment":%q}`, id)); code != 422 {
		t.Fatalf("citar lo borrado: %d %v", code, obj)
	}
}
