package issueimport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Un «GitLab» o un «GitHub» de quien importa puede no terminar nunca o mandar lo que quiera: nada de eso llena la memoria, lo que no
// cabe se dice y lo ya traído se queda.

const issuesPath = "/api/v4/projects/acme%2Fapp/issues"

// hostile arranca un GitLab que contesta bien a la comprobación y deja el resto a `serve`.
func hostile(t *testing.T, serve func(w http.ResponseWriter, r *http.Request, page int)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/acme%2Fapp":
			_, _ = w.Write([]byte(`{"path_with_namespace":"acme/app","issues_enabled":true}`))
		case "/api/v4/projects/acme%2Fapp/issues_statistics":
			_, _ = w.Write([]byte(`{}`))
		default:
			if strings.HasSuffix(r.URL.Path, "/links") {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			serve(w, r, max(page, 1))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func glHostile(n, notes int, description string) map[string]any {
	return map[string]any{"iid": n, "title": "Issue " + strconv.Itoa(n), "description": description, "state": "opened",
		"web_url": "https://example.test/i/" + strconv.Itoa(n), "author": map[string]any{"username": "x"}, "user_notes_count": notes,
		"created_at": "2024-03-01T10:00:00Z", "updated_at": "2024-03-02T10:00:00Z"}
}

func glNotes(page, n int, body string) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = map[string]any{"id": page*1000 + i, "body": body, "author": map[string]any{"username": "x"}, "created_at": "2024-03-02T09:00:00Z"}
	}
	return out
}

func next(w http.ResponseWriter, page int, v any) {
	w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
	_ = json.NewEncoder(w).Encode(v)
}

func setLimits(t *testing.T, change func(*issueimport.Limits)) {
	t.Helper()
	old := issueimport.DefaultLimits
	change(&issueimport.DefaultLimits)
	t.Cleanup(func() { issueimport.DefaultLimits = old })
}

func gitlabFrom(srv *httptest.Server) issueimport.StartInput {
	return issueimport.StartInput{Kind: issueimport.KindGitLab, Repo: "acme/app", Server: srv.URL}
}

func omitted(r issueimport.Run) string { return strings.Join(r.Omitted, " | ") }

func TestEndlessCommentsAreCutAndSaid(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.Comments, l.ThreadPages = 30, 5 })
	var asked, reactions atomic.Int32
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if r.URL.EscapedPath() == issuesPath {
			_ = json.NewEncoder(w).Encode([]any{glHostile(1, 5, "uno"), glHostile(2, 0, "dos")})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/award_emoji") {
			reactions.Add(1)
		} else {
			asked.Add(1)
		}
		next(w, page, glNotes(page, 20, "otra más"))
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Created != 2 || out.Comments != 30 {
		t.Fatalf("el issue se guarda con los que cupieron y la importación sigue: %+v", out)
	}
	if asked.Load() > 5 || !strings.Contains(omitted(out), "#1 de GitLab") {
		t.Fatalf("peticiones de notas = %d, quedó fuera = %q", asked.Load(), omitted(out))
	}
	// Las reacciones, que se piden por issue, tampoco siguen sin fin: como mucho las páginas de un hilo por cada uno.
	if n := reactions.Load(); n > 10 {
		t.Fatalf("peticiones de reacciones = %d", n)
	}
}

func TestEndlessPagesStopAndKeepWhatArrived(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.Pages = 4 })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) { next(w, page, []any{glHostile(page, 0, "x")}) })
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Failed || out.Created != 4 || !strings.Contains(out.Message, "pasa de 400 elementos") {
		t.Fatalf("sin fin: %+v", out)
	}
}

func TestEndlessGitHubListStops(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.Pages = 3 })
	e := setup(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/issues") {
			_, _ = w.Write([]byte(`{"full_name":"acme/app","has_issues":true}`))
			return
		}
		w.Header().Set("Link", "<"+srv.URL+"/repos/acme/app/issues?page=2>; rel=\"next\"")
		_ = json.NewEncoder(w).Encode([]any{ghIssue(1, "open", "", "x", 0, time.Unix(1, 0), time.Unix(1, 0))})
	}))
	t.Cleanup(srv.Close)
	e.mgr.GitHubBase = srv.URL
	out := e.run(t, issueimport.StartInput{})
	if out.Status != issueimport.Failed || out.Created != 1 || !strings.Contains(out.Message, "pasa de 300 elementos") {
		t.Fatalf("sin fin: %+v", out)
	}
}

// heapPeak mira el montón mientras corre fn y devuelve cuánto llegó a crecer.
func heapPeak(fn func()) uint64 {
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		var peak uint64
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapAlloc)
			select {
			case <-stop:
				done <- peak
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	fn()
	close(stop)
	peak := <-done
	return peak - min(peak, base.HeapAlloc)
}

func TestHugePagesDoNotFillMemory(t *testing.T) {
	chunk := strings.Repeat("a", 64<<10)
	for name, head := range map[string]string{"un elemento sin fin": `[{"iid":1,"description":"`, "millones de elementos": `[`} {
		t.Run(name, func(t *testing.T) {
			var sent atomic.Int64
			srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
				part := chunk
				if head == `[` {
					part = strings.Repeat("{},", len(chunk)/3)
				}
				_, _ = io.WriteString(w, head)
				for range 8192 { // hasta 512 MiB
					n, err := io.WriteString(w, part)
					sent.Add(int64(n))
					if err != nil {
						return
					}
				}
			})
			e := setup(t)
			var out issueimport.Run
			grew := heapPeak(func() { out = e.run(t, gitlabFrom(srv)) })
			t.Logf("el montón creció %d MiB como mucho; el servidor alcanzó a mandar %d MiB", grew>>20, sent.Load()>>20)
			if out.Status != issueimport.Failed || !strings.Contains(out.Message, "pasa de 3 MiB") {
				t.Fatalf("página enorme: %+v", out)
			}
			if grew > 64<<20 || sent.Load() > 64<<20 {
				t.Fatalf("se leyó o se guardó de más: montón %d MiB, enviado %d MiB", grew>>20, sent.Load()>>20)
			}
		})
	}
}

func TestTooManyElementsOrTooBigOnes(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.ElementBytes, l.CommentBytes = 10_000, 100_000 })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if r.URL.EscapedPath() == issuesPath {
			_ = json.NewEncoder(w).Encode([]any{glHostile(1, 0, strings.Repeat("x", 20_000)), glHostile(2, 50, "cabe")})
			return
		}
		_ = json.NewEncoder(w).Encode(glNotes(page, 50, strings.Repeat("y", 4000)))
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Created != 1 || out.Comments != 25 {
		t.Fatalf("el grande se salta y los comentarios se cortan por tamaño: %+v", out)
	}
	if s := omitted(out); !strings.Contains(s, "#2 de GitLab") || !strings.Contains(s, "elementos de GitLab") || !strings.Contains(s, "se saltaron: 1") {
		t.Fatalf("quedó fuera = %q", s)
	}

	setLimits(t, func(l *issueimport.Limits) { l.PageItems = 10 })
	many := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		_, _ = io.WriteString(w, "["+strings.Repeat("{},", 100)+"{}]")
	})
	if out := setup(t).run(t, gitlabFrom(many)); out.Status != issueimport.Failed || !strings.Contains(out.Message, "más de 10 elementos") {
		t.Fatalf("demasiados elementos: %+v", out)
	}
}

func TestOneImportPerPerson(t *testing.T) {
	release := make(chan struct{})
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		<-release
		_, _ = io.WriteString(w, "[]")
	})
	t.Cleanup(func() { close(release) })
	e := setup(t)
	ctx := context.Background()
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.proj.OrgID, Slug: "otra", Name: "otra", JigdProject: "otra", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	second := conv.Project{ID: other.ID, OrgID: e.cp.OrgID, OrgSlug: "equipo", Slug: "otra"}
	ana, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	in := gitlabFrom(srv)
	in.By, in.ByID = "bea", ana.ID
	if _, err := e.mgr.Start(ctx, e.cp, in); err != nil {
		t.Fatal(err)
	}
	if _, err := e.mgr.Start(ctx, second, in); !errors.Is(err, issueimport.ErrPerson) {
		t.Fatal(fmt.Sprint("la segunda de la misma persona: ", err))
	}
}

// retained es cuánto montón sigue ocupado después de fn.
func retained(fn func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.GC()
	runtime.ReadMemStats(&after)
	return after.HeapAlloc - min(after.HeapAlloc, before.HeapAlloc)
}

func TestClipDoesNotKeepTheOriginal(t *testing.T) {
	var keep []string
	kept := retained(func() {
		for i := range 200 {
			keep = append(keep, issueimport.Clip(strings.Repeat("x", 2<<20)+strconv.Itoa(i), 500))
		}
	})
	if runtime.KeepAlive(keep); kept > 16<<20 {
		t.Fatalf("200 recortes de 500 bytes retienen %d MiB", kept>>20)
	}
}

// El cuerpo de un error tampoco se lee entero, y mientras se comprueba el origen la persona ya cuenta como ocupada.
func TestHugeErrorBodyAndBusyWhileChecking(t *testing.T) {
	checking, release := make(chan struct{}, 8), make(chan struct{})
	body := `{"message":[` + strings.Repeat("{},", (8<<20)/3) + `{}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checking <- struct{}{}
		<-release
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	e := setup(t)
	in := gitlabFrom(srv)
	in.By, in.ByID = "ana", uuid.New()
	var err error
	done := make(chan struct{})
	grew := heapPeak(func() {
		go func() {
			defer close(done)
			_, err = e.mgr.Start(context.Background(), e.cp, in)
		}()
		<-checking
		other := e.cp
		other.ID = uuid.New()
		if _, err := e.mgr.Start(context.Background(), other, in); !errors.Is(err, issueimport.ErrPerson) {
			t.Error("mientras comprueba, la segunda de la misma persona:", err)
		}
		close(release)
		<-done
	})
	t.Logf("el montón creció %d MiB", grew>>20)
	if err == nil || len(err.Error()) > 300 || grew > 16<<20 {
		t.Fatalf("montón %d MiB, error %v", grew>>20, err)
	}
	if e.mgr.Busy(in.ByID) {
		t.Fatal("si la comprobación falla no queda nada en marcha")
	}
}

// Con el tope de todo lo descargado no se guarda un issue a medias: al volver a importar llega entero.
func TestSpentBudgetDoesNotSaveHalfAnIssue(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.Bytes = 3000 })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if r.URL.EscapedPath() == issuesPath {
			_ = json.NewEncoder(w).Encode([]any{glHostile(1, 4, "uno")})
			return
		}
		if page < 4 {
			next(w, page, glNotes(page, 1, strings.Repeat("z", 2000)))
			return
		}
		_ = json.NewEncoder(w).Encode(glNotes(page, 1, "fin"))
	})
	e := setup(t)
	out := e.run(t, gitlabFrom(srv))
	if out.Status != issueimport.Failed || out.Created != 0 || !strings.Contains(out.Message, "lo descargado") {
		t.Fatalf("con el tope gastado: %+v", out)
	}
	issueimport.DefaultLimits.Bytes = 1 << 30
	if out = e.run(t, gitlabFrom(srv)); out.Created != 1 || out.Comments != 4 {
		t.Fatalf("la siguiente lo trae entero: %+v", out)
	}
}

func TestImportStopsWhenThePersonCannot(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	who, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "marta", DisplayName: "Marta"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.proj.OrgID, UserID: who.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		var all []any
		for n := range 20 {
			all = append(all, glHostile((page-1)*20+n+1, 0, "x"))
		}
		if page == 1 {
			next(w, page, all)
			return
		}
		if err := e.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: who.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(all)
	})
	az := authz.New(e.q)
	in := gitlabFrom(srv)
	in.ByID = who.ID
	in.Check = func(ctx context.Context) error {
		return az.Recheck(ctx, &who.ID, authz.ProjectSettings, authz.ProjectRes(e.proj))
	}
	out := e.run(t, in)
	if out.Status != issueimport.Failed || out.Created != 20 || !strings.Contains(out.Message, "deshabilitada") {
		t.Fatalf("debía pararse conservando lo traído: %+v", out)
	}
}

// Con un origen lento, el permiso no espera a que pasen veinte issues: se mira otra vez antes de escribir.
func TestImportRechecksByTimeBeforeWriting(t *testing.T) {
	e := setup(t)
	var ticks, checks atomic.Int64
	e.mgr.Now = func() time.Time { return time.Unix(0, 0).Add(time.Duration(ticks.Add(1)) * 2 * time.Minute) }
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		_ = json.NewEncoder(w).Encode([]any{glHostile(1, 0, "x"), glHostile(2, 0, "x")})
	})
	in := gitlabFrom(srv)
	in.Check = func(context.Context) error {
		if checks.Add(1) > 1 {
			return authz.ErrRevoked
		}
		return nil
	}
	if out := e.run(t, in); out.Status != issueimport.Failed || out.Created != 0 || out.Failed != 0 {
		t.Fatalf("debía pararse antes de escribir: %+v", out)
	}
}

// Una página que no cabe se vuelve a pedir más pequeña, sin perder ni repetir elementos.
func TestBigPageIsAskedAgainSmaller(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.PageBytes, l.Pages = 40_000, 2 }) // caben 200 elementos, en páginas del tamaño que sea
	var asked []string
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		asked = append(asked, strconv.Itoa(page)+"/"+strconv.Itoa(per))
		var all []any
		for n := (page - 1) * per; n < min(page*per, 120); n++ {
			size := 10
			if n >= 100 {
				size = 3000 // la segunda página de cien no cabe
			}
			all = append(all, glHostile(n+1, 0, strings.Repeat("d", size)))
		}
		if page*per < 120 {
			next(w, page, all)
			return
		}
		_ = json.NewEncoder(w).Encode(all)
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Created != 120 || out.Unchanged != 0 || !slices.Contains(asked, "11/10") {
		t.Fatalf("%+v, pedidas %v", out, asked)
	}
}

// Un elemento que no cabe ni pedido solo se salta, se dice, y la lista sigue.
func TestElementBiggerThanAPageIsSkipped(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.PageBytes = 40_000 })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		var all []any
		for n := (page - 1) * per; n < min(page*per, 5); n++ {
			size := 10
			if n == 1 {
				size = 60_000
			}
			all = append(all, glHostile(n+1, 0, strings.Repeat("d", size)))
		}
		if page*per < 5 {
			next(w, page, all)
			return
		}
		_ = json.NewEncoder(w).Encode(all)
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Created != 4 || len(out.Omitted) != 1 {
		t.Fatalf("%+v", out)
	}
}

// Sin memoria a mitad, la importación se para sin guardar el issue a medias.
func TestNoMemoryHalfwayStopsWithoutSavingHalf(t *testing.T) {
	before := tope.Heavy.Total()
	t.Cleanup(func() { tope.Heavy.SetTotal(before) })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if strings.HasSuffix(r.URL.Path, "/notes") {
			tope.Heavy.SetTotal(1 << 20)
			_, _ = w.Write([]byte("[]"))
			return
		}
		_ = json.NewEncoder(w).Encode([]any{glHostile(1, 3, "uno")})
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Failed || out.Created != 0 || !strings.Contains(out.Message, "ocupado") {
		t.Fatalf("%+v", out)
	}
}

// Un comentario que no cabe se salta y se dice de qué issue.
func TestSkippedCommentNamesItsIssue(t *testing.T) {
	setLimits(t, func(l *issueimport.Limits) { l.PageBytes = 40_000 })
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if !strings.HasSuffix(r.URL.Path, "/notes") {
			_ = json.NewEncoder(w).Encode([]any{glHostile(7, 3, "uno")})
			return
		}
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		var all []any
		for n := (page - 1) * per; n < min(page*per, 3); n++ {
			body := "corto"
			if n == 1 {
				body = strings.Repeat("d", 60_000)
			}
			all = append(all, map[string]any{"id": n + 1, "body": body, "author": map[string]any{"username": "x"}, "created_at": "2026-01-01T00:00:00Z"})
		}
		if page*per < 3 {
			next(w, page, all)
			return
		}
		_ = json.NewEncoder(w).Encode(all)
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Comments != 2 || !strings.Contains(strings.Join(out.Omitted, "|"), "#7 de GitLab: comentarios demasiado grandes") {
		t.Fatalf("%+v", out)
	}
}

// Un texto que no cabe entra recortado, y el resumen dice de qué issue es.
func TestCutTextsAreSaid(t *testing.T) {
	long := strings.Repeat("d", conv.MaxBody+100)
	srv := hostile(t, func(w http.ResponseWriter, r *http.Request, page int) {
		if !strings.HasSuffix(r.URL.Path, "/notes") {
			_ = json.NewEncoder(w).Encode([]any{glHostile(3, 1, long)})
			return
		}
		_ = json.NewEncoder(w).Encode(glNotes(page, 1, long))
	})
	out := setup(t).run(t, gitlabFrom(srv))
	if out.Status != issueimport.Done || out.Created != 1 || !strings.Contains(omitted(out), "#3 (descripción)") || !strings.Contains(omitted(out), "#3 (comentarios: 1)") {
		t.Fatalf("%+v", out)
	}
}
