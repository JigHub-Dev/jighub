package jigd

import (
	"encoding/json"
	"testing"
)

// Lo que anota jig manda sobre el motivo, que solo cuenta cuando jig no sabe el origen.
func TestDeDondeVieneLoRetenido(t *testing.T) {
	for name, c := range map[string]struct {
		body    string
		graft   *GraftFrom
		reverts uint64
	}{
		"injerto anotado":       {`{"provenance_v":1,"grafted_from":{"trunk":"v1","from":2,"to":4,"squash":true,"exact":false},"reverts":null,"motive":"grafted"}`, &GraftFrom{Trunk: "v1", From: 2, To: 4, Squash: true}, 0},
		"reversión anotada":     {`{"provenance_v":1,"grafted_from":null,"reverts":7,"motive":"undo"}`, nil, 7},
		"el motivo no engaña":   {`{"provenance_v":1,"grafted_from":null,"reverts":null,"motive":"x (injerto de v1@2)"}`, nil, 0},
		"desconocido, injerto":  {`{"provenance_v":1,"provenance_unknown":true,"motive":"x (injerto de v1@2)"}`, &GraftFrom{Trunk: "v1", From: 2, To: 2}, 0},
		"ni como reversión":     {`{"provenance_v":1,"grafted_from":null,"reverts":null,"motive":"x (revierte @2)"}`, nil, 0},
		"desconocido, revierte": {`{"provenance_v":1,"provenance_unknown":true,"motive":"x (revierte @2)"}`, nil, 2},
		"manda lo anotado":      {`{"provenance_v":1,"grafted_from":{"trunk":"v1","from":3,"to":3},"reverts":null,"motive":"x (injerto de v2@9)"}`, &GraftFrom{Trunk: "v1", From: 3, To: 3}, 0},
		"sin anotar, uno":       {`{"motive":"x (injerto de @2)"}`, &GraftFrom{Trunk: Principal, From: 2, To: 2}, 0},
		"sin anotar, varios":    {`{"motive":"x (injerto de v1@2..v1@5)"}`, &GraftFrom{Trunk: "v1", From: 2, To: 5}, 0},
		"sin anotar, revierte":  {`{"motive":"x (revierte @3) (revierte @12)"}`, nil, 12},
		"injerto de reversión":  {`{"motive":"x (revierte @3) (injerto de @9)"}`, &GraftFrom{Trunk: Principal, From: 9, To: 9}, 0},
		"sin nada":              {`{"motive":"revierte @3; injerto de @2"}`, nil, 0},
	} {
		var a Approval
		if err := json.Unmarshal([]byte(c.body), &a); err != nil {
			t.Fatal(name, err)
		}
		g := a.Graft()
		if (g == nil) != (c.graft == nil) || g != nil && *g != *c.graft || a.RevertOf() != c.reverts {
			t.Errorf("%s: injerto %+v y reversión %d; quería %+v y %d", name, g, a.RevertOf(), c.graft, c.reverts)
		}
	}
}
