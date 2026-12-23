package web

import "testing"

func TestReviewableConfig(t *testing.T) {
	for _, rel := range []string{".editorconfig", ".gitattributes", "web/.editorconfig", ".jighub/autoria-ignorar", ".jighub/DISCUSSION_TEMPLATE/ideas.md", ".Jighub/welcome.md"} {
		if !reviewableConfig(rel) {
			t.Errorf("%s se revisa", rel)
		}
	}
	// Las plantillas de issue y CODEOWNERS ya tienen su aviso.
	for _, rel := range []string{".jighub/ISSUE_TEMPLATE/a.yml", "CODEOWNERS", "main.go", "jighub/x", "a/editorconfig", "a/.gitattributes"} {
		if reviewableConfig(rel) {
			t.Errorf("%s no", rel)
		}
	}
}
