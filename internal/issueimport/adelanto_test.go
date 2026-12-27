package issueimport_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Con cupo de sobra se piden cosas antes de necesitarlas: queda lo mismo que pidiéndolas de una en una, ninguna se pide dos
// veces y van varias a la vez. Con el cupo sin clave, nada va por delante.
func TestRequestsAreAskedAheadOnlyWithSpareQuota(t *testing.T) {
	run := func(budget int) (env, int32, []string) {
		e := setup(t)
		seedThreads(e.fake, 60, allOpen, func(k int) int { return k % 4 })
		for _, k := range []int{3, 9, 21, 33, 47} { // con un comentario muy posterior
			e.fake.comments[k] = append(e.fake.comments[k], ghComment(k*100+50, "tarde", listStart.Add(time.Duration(2000+k)*time.Hour)))
			e.fake.issues[k-1]["comments"] = len(e.fake.comments[k])
		}
		e.fake.budget = budget
		var now, most atomic.Int32
		serve := e.fake.srv.Config.Handler
		e.fake.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := now.Add(1)
			defer now.Add(-1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(10 * time.Millisecond)
			serve.ServeHTTP(w, r)
		})
		r := e.run(t, issueimport.StartInput{IncludeClosed: true})
		if r.Status != issueimport.Done || r.Created != 60 || r.Comments != 95 || r.Failed != 0 {
			t.Fatalf("%+v", r)
		}
		e.fake.mu.Lock()
		defer e.fake.mu.Unlock()
		return e, most.Load(), slices.Clone(e.fake.paths)
	}
	ahead, together, asked := run(5000)
	serial, alone, one := run(0) // 59 peticiones restantes: como sin token
	if alone != 1 || together < 2 || together > 5 {
		t.Fatalf("a la vez: %d con cupo de sobra y %d sin él", together, alone)
	}
	sorted := slices.Clone(asked)
	slices.Sort(sorted)
	if len(slices.Compact(sorted)) != len(asked) || len(asked) > len(one)+1 {
		t.Fatalf("%d peticiones por delante y %d de una en una:\n%v", len(asked), len(one), asked)
	}
	for k := 1; k <= 60; k++ {
		if got, want := thread(t, ahead, k), thread(t, serial, k); !slices.Equal(got, want) {
			t.Fatalf("issue %d:\n%v\nde una en una:\n%v", k, got, want)
		}
	}
}

// storedTexts guarda los textos importados como la web, sin imágenes.
type storedTexts struct{ q *store.Queries }

func (s storedTexts) ImportedTexts(ctx context.Context, p conv.Project, number int) ([]issueimport.ImportedText, error) {
	rows, err := s.q.ListImportedIssueTexts(ctx, store.ListImportedIssueTextsParams{ProjectID: p.ID, SubjectKey: strconv.Itoa(number)})
	out := make([]issueimport.ImportedText, len(rows))
	for n, r := range rows {
		out[n] = issueimport.ImportedText{ID: r.ID, Body: r.Body}
	}
	return out, err
}

func (storedTexts) AddPicture(context.Context, conv.Project, uuid.UUID, uuid.UUID, []byte) (string, error) {
	return "", issueimport.ErrPicture
}

func (s storedTexts) SetImportedText(ctx context.Context, id uuid.UUID, old, body string) error {
	_, err := s.q.SetImportedText(ctx, store.SetImportedTextParams{ID: id, OldBody: old, Body: body})
	return err
}

// Las direcciones completas de issues y comentarios que también entraron acaban llevando a los de aquí.
func TestImportedAddressesLeadToTheImportedIssues(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	e.mgr.Pictures = storedTexts{e.q}
	const u = "https://github.com/acme/app/issues/"
	e.fake.issues[4]["body"] = "Como " + u + "1#issuecomment-101 y " + u + "4, no " + u + "2."
	if r := e.run(t, issueimport.StartInput{IncludeClosed: true}); r.Status != issueimport.Done || r.Created != 4 {
		t.Fatalf("%+v", r)
	}
	c, err := e.conv.Load(context.Background(), issues.Subject(e.cp, 4), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	html := string(c.Description.HTML)
	for _, want := range []string{`href="/equipo/app/issues/1#c-`, "#1 (comentario)", `href="/equipo/app/issues/3"`, `href="` + u + `2"`, `href="` + u + `5"`} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q en %s", want, html)
		}
	}
}
