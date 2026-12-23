package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func init() {
	e := herramientas["list_boards"]
	e.args = []map[string]any{{"project": "a/b"}, {"project": "a/b", "state": "all", "author": "ana", "label": "bug", "milestone": "v1", "query": "x", "cursor": "c"}}
	herramientas["list_proposals"] = e
}

func TestListProposalsFiltra(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"number":4,"title":"Arreglar el arranque","state":"open","version":2,"author":"bot","author_kind":"agent",`+
		`"files":3,"added":10,"removed":1,"review":"request_changes","check":"conflict","auto_merge_pending":true,"on":3}],"next_cursor":"Nw"}`, &seen)
	got, err := s.listProposals(ctx, listProposalsInput{Project: "a/b", Author: "@ana", Label: "buen primer cambio", Milestone: "v1", Query: "login", cursorInput: cursorInput{Cursor: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "GET /api/v1/projects/a/b/proposals?author=ana&q=login+etiqueta%3A%22buen+primer+cambio%22+hito%3A%22v1%22&cursor=c"; seen != want {
		t.Errorf("pidió %q", seen)
	}
	for _, want := range []string{"#4 Arreglar el arranque · abierta · versión 2 · de: bot (agente) · 3 archivos +10 -1", "cambios pedidos, ya no entra limpia", "se une sola", "encima de #3", "Nw"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}

func TestListProposalsConIsBuscaEnTodas(t *testing.T) {
	for _, c := range []struct {
		in   listProposalsInput
		want string
	}{
		{listProposalsInput{}, "/p/proposals"},
		{listProposalsInput{Query: "is:unida"}, "/p/proposals?q=is%3Aunida&state=all"},
		{listProposalsInput{Query: "is:agente", State: "open"}, "/p/proposals?q=is%3Aagente&state=open"},
	} {
		if got := listProposalsPath("/p", c.in); got != c.want {
			t.Errorf("%+v: %q", c.in, got)
		}
	}
}
