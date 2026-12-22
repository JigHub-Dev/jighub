package jigd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"jighub/internal/jigd"
)

// Solo CloseRetiredTrunk pide el permiso de cerrar sin persona: es de esa sola operación, no lleva a nadie aunque el contexto
// traiga una identidad, no se guarda y ningún otro camino marca la petición.
func TestNetCierreDeUnTroncoRetirado(t *testing.T) {
	c, auth, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/{op}", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			var req struct{ ID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			_, _ = fmt.Fprintf(w, `{"id":%q,"ok":true,"result":{}}`, req.ID)
		})
	})
	asAna := jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"})
	for range 2 {
		if err := c.CloseRetiredTrunk(asAna, "app", jigd.TrunkCloseInput{Name: "propuesta/1", Reason: "stale"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(auth.calls) != 2 {
		t.Fatalf("el token de cierre no se guarda: %+v", auth.calls)
	}
	for _, r := range auth.calls {
		if r.Scope != "project:app:trunk_close" || r.Retired != "propuesta/1" || r.Handle != "" || r.ActAs != "" {
			t.Fatalf("petición de cierre: %+v", r)
		}
	}

	auth.calls = nil
	for _, call := range []func() error{
		func() error { return c.TrunkClose(asAna, "app", jigd.TrunkCloseInput{Name: "propuesta/1"}) },
		func() error {
			return c.TrunkClose(context.Background(), "app", jigd.TrunkCloseInput{Name: "propuesta/1"})
		},
		func() error {
			return c.TrunkCreate(asAna, "app", jigd.TrunkCreateInput{Name: "propuesta/1", Purpose: "x"})
		},
		func() error { return c.MarkDelete(asAna, "app", "v1", "x", "ana") },
		func() error {
			_, err := c.Graft(asAna, jigd.GraftInput{Project: "app", Source: "propuesta/1@2", Motive: "x"})
			return err
		},
	} {
		if err := call(); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range auth.calls {
		if r.Retired != "" || r.Scope != "project:app:trunk" {
			t.Errorf("otro camino pidió el permiso de cierre: %+v", r)
		}
	}
}
