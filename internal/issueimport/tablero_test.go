package issueimport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGitHubProjectStatusPicksTheColumn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"repository":{"issues":{"pageInfo":{"hasNextPage":false},"nodes":[
{"number":1,"projectItems":{"nodes":[{"fieldValueByName":{"name":"In Progress"},"target":{"date":"2027-02-01"},"estimate":{"number":5},"fieldValues":{"nodes":[{},{"name":"In Progress","field":{"name":"Status"}},{"name":"P1","field":{"name":"Priority"}},{"title":"Sprint 3","field":{"name":"Sprint"}}]}}]}},
{"number":2,"projectItems":{"nodes":[{"fieldValueByName":{"name":"In progress"}},{"fieldValueByName":{"name":"In review"}}]}},
{"number":3,"projectItems":{"nodes":[{"fieldValueByName":{"name":"Todo"}},{"fieldValueByName":null}]}}]}}}}`)
	}))
	t.Cleanup(srv.Close)
	g := NewGitHub("token-de-prueba", Repo{Owner: "acme", Name: "app"})
	g.Base = srv.URL
	got, err := g.boardColumns(context.Background())
	if err != nil || len(got) != 2 || got[1].Column != "doing" || got[2].Column != "review" || got[1].Due != "2027-02-01" ||
		got[1].Estimate == nil || *got[1].Estimate != 5 || got[1].Fields != "`Priority: P1`, `Sprint: Sprint 3`" {
		t.Fatalf("columnas %v %v", got, err)
	}
}
