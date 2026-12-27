package issueimport_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"jighub/internal/issueimport"
)

// seedMany pone n issues de GitHub, cada uno con un comentario, de diez en diez por página.
func seedMany(f *fakeGitHub, n int) {
	t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	f.perPage = 10
	for k := 1; k <= n; k++ {
		f.issues = append(f.issues, ghIssue(k, "open", "", "texto", 1, t0.Add(time.Duration(k)*time.Minute), t0.Add(time.Duration(k)*time.Hour)))
		f.comments[k] = []map[string]any{{"id": k*10 + 1, "body": fmt.Sprintf("comentario %d", k), "html_url": "https://github.com/acme/app",
			"user": map[string]any{"login": "octo-cat"}, "created_at": "2024-03-02T09:00:00Z"}}
	}
}

// Un issue que la base no admite no se lleva a los demás de su tanda, ni deja huecos en los números.
func TestBadIssueDoesNotSinkItsBatch(t *testing.T) {
	e := setup(t)
	seedMany(e.fake, 60)
	e.fake.comments[30][0]["body"] = "con un nulo \x00"
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 59 || r.Failed != 1 || r.Comments != 59 {
		t.Fatalf("%+v", r)
	}
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "#30 ") {
		t.Fatalf("debe decir cuál falló: %v", r.Errors)
	}
	i, err := e.svc.Load(context.Background(), e.cp, 59)
	if err != nil || i.Title != "Issue 60 de GitHub" {
		t.Fatalf("sin huecos: %+v %v", i, err)
	}
}

// Cortada en mitad de una tanda, lo ya traído queda guardado y la siguiente sigue sin duplicar.
func TestBatchCutHalfwayResumesWithoutDuplicates(t *testing.T) {
	e := setup(t)
	seedMany(e.fake, 120)
	ctx := context.Background()
	// El cupo se acaba a mitad de la segunda tanda, pidiendo hilo a hilo.
	e.fake.noRepoList = true
	e.fake.budget = 85
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.RateLimited || r.Created <= 50 || r.Created >= 100 || r.Comments != r.Created {
		t.Fatalf("%+v", r)
	}
	comments, spent := 0, 0
	for _, p := range e.fake.paths {
		if strings.HasPrefix(p, "/search/") { // no gastan cupo
			continue
		}
		path := strings.Split(p, "?")[0] // la lista de todo el repositorio también se pide una vez, y no está
		if spent++; spent <= 85 && path != "/repos/acme/app/issues/comments" && strings.HasSuffix(path, "/comments") {
			comments++
		}
	}
	if r.Created != comments {
		t.Fatalf("se trajeron %d hilos y se guardaron %d issues", comments, r.Created)
	}
	e.fake.mu.Lock()
	e.fake.budget, e.fake.served = 0, 0
	e.fake.mu.Unlock()
	r2 := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r2.Status != issueimport.Done || r2.Created != 120-r.Created || r2.Unchanged != r.Created || r2.Comments != 120-r.Created {
		t.Fatalf("%+v tras %+v", r2, r)
	}
	for k := 1; k <= 120; k += 7 {
		i, err := e.svc.Load(ctx, e.cp, k)
		if err != nil || i.Title != fmt.Sprintf("Issue %d de GitHub", k) {
			t.Fatalf("número %d: %+v %v", k, i, err)
		}
		if n, _ := e.conv.Counts(ctx, e.cp, "issue", []string{fmt.Sprint(k)}); n[fmt.Sprint(k)] != 1 {
			t.Fatalf("número %d: %v comentarios", k, n)
		}
	}
	if _, err := e.svc.Load(ctx, e.cp, 121); err == nil {
		t.Fatal("se duplicó algo")
	}
}

// El origen puede repetir un issue al paginar: entra una sola vez.
func TestRepeatedIssueInABatchEntersOnce(t *testing.T) {
	e := setup(t)
	seedMany(e.fake, 8)
	e.fake.issues = append(e.fake.issues[:5], append([]map[string]any{e.fake.issues[2]}, e.fake.issues[5:]...)...)
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 8 || r.Unchanged != 1 || r.Failed != 0 || r.Comments != 8 {
		t.Fatalf("%+v", r)
	}
}
