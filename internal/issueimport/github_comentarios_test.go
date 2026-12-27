package issueimport_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
)

var listStart = time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)

func ghComment(id int, body string, at time.Time) map[string]any {
	stamp := at.UTC().Format(time.RFC3339)
	return map[string]any{"id": id, "body": body, "html_url": fmt.Sprintf("https://github.com/acme/app#issuecomment-%d", id),
		"user": map[string]any{"login": "octo-cat"}, "created_at": stamp, "updated_at": stamp}
}

// seedThreads pone n issues, uno por hora; comments dice cuántos comentarios tiene cada uno, escritos en los minutos siguientes.
func seedThreads(f *fakeGitHub, n int, state func(int) string, comments func(int) int) {
	f.perPage = 5
	for k := 1; k <= n; k++ {
		at := listStart.Add(time.Duration(k) * time.Hour)
		f.issues = append(f.issues, ghIssue(k, state(k), "", "texto", comments(k), at, at))
		for j := range comments(k) {
			f.comments[k] = append(f.comments[k], ghComment(k*100+j, fmt.Sprintf("issue %d comentario %d", k, j), at.Add(time.Duration(j+1)*time.Minute)))
		}
	}
}

// thread es el hilo importado de un issue: cuándo y qué, en su orden.
func thread(t *testing.T, e env, number int) []string {
	t.Helper()
	c, err := e.conv.Load(context.Background(), issues.Subject(e.cp, number), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, en := range c.Entries {
		if en.Thread != nil {
			out = append(out, en.Thread.Root.CreatedAt.UTC().Format(time.RFC3339)+" "+string(en.Thread.Root.HTML))
		}
	}
	return out
}

// commentRequests son las peticiones de la lista del repositorio y las de hilos.
func commentRequests(f *fakeGitHub) (list, threads int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.paths {
		switch path := strings.Split(p, "?")[0]; {
		case path == "/repos/acme/app/issues/comments":
			list++
		case strings.HasSuffix(path, "/comments"):
			threads++
		}
	}
	return list, threads
}

func allOpen(int) string { return "open" }

// Con la lista del repositorio quedan los mismos comentarios, en el mismo orden, que pidiendo hilo a hilo, y con menos
// peticiones. Los de un pull request se ignoran.
func TestRepoCommentListLeavesTheSameAsThreads(t *testing.T) {
	seed := func(f *fakeGitHub) {
		seedThreads(f, 40, allOpen, func(k int) int { return k % 4 })
		for _, pr := range []int{10, 22} {
			f.issues[pr-1]["pull_request"] = map[string]any{"url": "x"}
		}
		// Uno muy posterior a su issue, otro cuyo id no sigue la hora, y uno que la cuenta incluye pero GitHub no enseña.
		f.comments[1] = append(f.comments[1], ghComment(199, "tarde", listStart.Add(2000*time.Hour)))
		f.issues[0]["comments"] = 2
		f.comments[7][0]["created_at"], f.comments[7][2]["created_at"] = f.comments[7][2]["created_at"], f.comments[7][0]["created_at"]
		f.issues[12]["comments"] = 2
	}
	list, threads := setup(t), setup(t)
	seed(list.fake)
	seed(threads.fake)
	threads.fake.noRepoList = true
	a := list.run(t, issueimport.StartInput{IncludeClosed: true})
	b := threads.run(t, issueimport.StartInput{IncludeClosed: true})
	if a.Status != issueimport.Done || b.Status != issueimport.Done || a.Created != 38 || a.Created != b.Created || a.Comments != b.Comments || a.Failed != 0 {
		t.Fatalf("%+v\n%+v", a, b)
	}
	// Los números de aquí son seguidos: los dos pull requests no gastan ninguno.
	for k := 1; k <= 38; k++ {
		if got, want := thread(t, list, k), thread(t, threads, k); !slices.Equal(got, want) {
			t.Fatalf("issue %d:\n%v\nhilo a hilo:\n%v", k, got, want)
		}
	}
	if got := thread(t, list, 1); len(got) != 2 {
		t.Fatalf("falta el comentario tardío: %v", got)
	}
	l, n := commentRequests(list.fake)
	_, byThread := commentRequests(threads.fake)
	if l == 0 || l+n >= byThread {
		t.Fatalf("%d de lista y %d de hilos, contra %d", l, n, byThread)
	}
}

// Donde casi nada de lo comentado se importa, no se recorre la lista entera: como mucho dos peticiones más que hilo a hilo.
func TestRepoCommentListIsBoundedWhenLittleIsImported(t *testing.T) {
	e := setup(t)
	open := func(k int) string {
		if k%10 == 0 {
			return "open"
		}
		return "closed"
	}
	seedThreads(e.fake, 60, open, func(int) int { return 5 })
	r := e.run(t, issueimport.StartInput{})
	if r.Status != issueimport.Done || r.Created != 6 || r.Comments != 30 {
		t.Fatalf("%+v", r)
	}
	if list, threads := commentRequests(e.fake); list+threads > 6+2 {
		t.Fatalf("%d de lista y %d de hilos", list, threads)
	}
}

// Un comentario muy posterior en un issue viejo no hace leer toda la lista antes de guardar nada: con el cupo justo se avanza y
// la siguiente pasada termina sin repetir.
func TestRepoCommentListResumesAfterRateLimit(t *testing.T) {
	e := setup(t)
	seedThreads(e.fake, 60, allOpen, func(int) int { return 1 })
	e.fake.comments[1] = append(e.fake.comments[1], ghComment(199, "tarde", listStart.Add(2000*time.Hour)))
	e.fake.issues[0]["comments"] = 2
	e.fake.budget = 9
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.RateLimited || r.Created == 0 || r.Created >= 60 {
		t.Fatalf("%+v", r)
	}
	e.fake.mu.Lock()
	e.fake.budget, e.fake.served = 0, 0
	e.fake.mu.Unlock()
	r2 := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r2.Status != issueimport.Done || r2.Created != 60-r.Created || r2.Unchanged != r.Created || r2.Comments != 61-r.Comments {
		t.Fatalf("%+v tras %+v", r2, r)
	}
	for k := 1; k <= 60; k++ {
		want := 1
		if k == 1 {
			want = 2
		}
		if got := thread(t, e, k); len(got) != want {
			t.Fatalf("issue %d: %v", k, got)
		}
	}
}

// GitHub corta las listas muy largas a partir de cierta página: se sigue desde lo último leído.
func TestRepoCommentListGoesOnPastItsPageLimit(t *testing.T) {
	e := setup(t)
	seedThreads(e.fake, 60, allOpen, func(int) int { return 1 })
	e.fake.repoPages = 3
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 60 || r.Comments != 60 {
		t.Fatalf("%+v", r)
	}
	if list, threads := commentRequests(e.fake); threads != 0 || list > 20 {
		t.Fatalf("%d de lista y %d de hilos", list, threads)
	}
}
