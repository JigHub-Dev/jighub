package jigd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/jigd"
)

// Por la red, un jigd con `host_only` contesta `no_server_folders` a lo que trae `folder`: así sabe jighub que tampoco admitirá
// `git_push`. Por el socket no se pregunta.
func TestAdmiteGitPush(t *testing.T) {
	ctx := context.Background()
	for name, hostOnly := range map[string]bool{"solo aloja": true, "admite": false} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID   string         `json:"id"`
					Op   string         `json:"op"`
					Args map[string]any `json:"args"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Op != "ping" {
					t.Errorf("se esperaba un ping: %q %v", req.Op, err)
				}
				if _, ok := req.Args["folder"]; ok && hostOnly {
					w.WriteHeader(http.StatusUnprocessableEntity)
					fmt.Fprintf(w, `{"id":%q,"ok":false,"error":{"code":"Unsupported","message":"este servidor no guarda copias de trabajo","details":{"reason":"no_server_folders"}}}`, req.ID)
					return
				}
				fmt.Fprintf(w, `{"id":%q,"ok":true,"result":{"capabilities":[]}}`, req.ID)
			}))
			defer srv.Close()
			c, err := jigd.NewNet(jigd.NetConfig{URL: srv.URL, Auth: &fakeAuth{}})
			if err != nil {
				t.Fatal(err)
			}
			ok, err := c.AcceptsGitPush(ctx)
			if err != nil || ok == hostOnly {
				t.Fatalf("admite = %v, %v", ok, err)
			}
		})
	}
	if ok, err := jigd.New("/no/existe.sock").AcceptsGitPush(ctx); err != nil || !ok {
		t.Fatalf("por el socket siempre admite, sin conectar: %v, %v", ok, err)
	}
}
