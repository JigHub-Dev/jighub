package issueimport_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
)

// texts es la descripción y el primer comentario del issue #1, como se guardaron.
func (e env) texts(t *testing.T) (desc, first string, all conv.Conversation) {
	t.Helper()
	c, err := e.conv.Load(context.Background(), issues.Subject(e.cp, 1), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range c.Entries {
		if en.Thread != nil {
			return c.Description.Raw, en.Thread.Root.Raw, c
		}
	}
	return c.Description.Raw, "", c
}

func noOneReacted(t *testing.T, c conv.Conversation) {
	t.Helper()
	if len(c.Description.Reactions) != 0 {
		t.Fatalf("reacciones atribuidas a alguien: %+v", c.Description.Reactions)
	}
	for _, en := range c.Entries {
		if en.Thread != nil && len(en.Thread.Root.Reactions) != 0 {
			t.Fatalf("reacciones atribuidas a alguien: %+v", en.Thread.Root.Reactions)
		}
	}
}

func TestGitHubImportKeepsReactionCounts(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	e.fake.issues[0]["reactions"] = map[string]any{"total_count": 6, "+1": 3, "-1": 0, "laugh": 1, "hooray": 0, "confused": 0, "heart": 0, "rocket": 2, "eyes": -4, "otra": 9}
	e.fake.comments[1][0]["reactions"] = map[string]any{"total_count": 1, "heart": 1}
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done {
		t.Fatalf("resumen = %+v", r)
	}
	desc, first, c := e.texts(t)
	if !strings.Contains(desc, "Reacciones en GitHub al importar: 👍 ×3, 😄 ×1, 🚀 ×2.") {
		t.Fatalf("descripción:\n%s", desc)
	}
	if !strings.HasSuffix(first, "*Reacciones en GitHub al importar: ❤️ ×1*") {
		t.Fatalf("comentario:\n%s", first)
	}
	noOneReacted(t, c)
	// Repetir no duplica ni vuelve a escribir.
	if again := e.run(t, issueimport.StartInput{IncludeClosed: true}); again.Created != 0 || again.Updated != 0 || again.Comments != 0 {
		t.Fatalf("repetir = %+v", again)
	}
	if d2, c2, _ := e.texts(t); d2 != desc || c2 != first {
		t.Fatalf("cambió al repetir:\n%s\n%s", d2, c2)
	}
}

func TestGitLabImportKeepsIssueReactions(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	f.issues[0]["upvotes"], f.issues[0]["downvotes"] = 2, 0
	award := func(name string) map[string]any {
		return map[string]any{"name": name, "user": map[string]any{"username": "ana"}}
	}
	f.awards = map[int][]map[string]any{1: {award("thumbsup"), award("thumbsup_tone2"), award("tada"), award("cactus")}}
	r := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true, Token: "glpat-x"})
	if r.Status != issueimport.Done || len(r.Omitted) != 0 {
		t.Fatalf("resumen = %+v", r)
	}
	desc, _, c := e.texts(t)
	if !strings.Contains(desc, "Reacciones en GitLab al importar: 👍 ×2, 🎉 ×1.") {
		t.Fatalf("descripción:\n%s", desc)
	}
	noOneReacted(t, c) // «ana» reaccionó allí: aquí no se le atribuye
	// Repetir no vuelve a pedirlas.
	before := len(f.paths)
	e.runGL(t, f, issueimport.StartInput{IncludeClosed: true, Token: "glpat-x"})
	for _, p := range f.paths[before:] {
		if strings.Contains(p, "award_emoji") {
			t.Fatalf("pidió reacciones de un issue ya importado: %s", p)
		}
	}
}

func TestGitLabReactionsRefused(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	f.issues[0]["upvotes"] = 2
	f.private = true // award_emoji pide token, como las notas
	r := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 4 {
		t.Fatalf("el issue entra aunque no se lean las reacciones: %+v", r)
	}
	if desc, _, _ := e.texts(t); !strings.Contains(desc, "👍 ×2.") {
		t.Fatalf("se perdió el 👍 de la lista:\n%s", desc)
	}
	if got := strings.Join(r.Omitted, "\n"); !strings.Contains(got, "las reacciones de 4 issues de GitLab") {
		t.Fatalf("no se dijo: %q", got)
	}
	asked := 0
	for _, p := range f.paths {
		if strings.Contains(p, "award_emoji") {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("insistió tras el rechazo: %d peticiones", asked)
	}
}
