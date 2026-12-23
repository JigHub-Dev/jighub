package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Con etag, borrar va con If-Match y un texto que ya es otro no se borra; sin él, como siempre.
func TestBorrarUnComentarioSinPisarPorMCP(t *testing.T) {
	var condition, method string
	changed := false
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		condition, method = r.Header.Get("If-Match"), r.Method
		if changed {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste."}}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	in := deleteCommentInput{Project: "a/b", CommentID: "00000000-0000-0000-0000-000000000001", Issue: 1, ETag: "abc"}

	if got, err := s.deleteComment(ctx, in); err != nil || method != http.MethodDelete || condition != `"abc"` || got != "Comentario borrado." {
		t.Fatalf("con etag: %v %q %q %q", err, method, condition, got)
	}
	in.ETag = ""
	if _, err := s.deleteComment(ctx, in); err != nil || condition != "" {
		t.Fatalf("sin etag: %v %q", err, condition)
	}
	changed, in.ETag = true, "abc"
	if got, err := s.deleteComment(ctx, in); err == nil || got != "" || !strings.Contains(err.Error(), "edit_comment sin body") {
		t.Fatalf("ya es otro: %v %q", err, got)
	}
}

// queue_limits dice a quién frenó el cortacircuitos y upstream_changes con propose, qué saldría al proponer desde el derivado.
func TestFrenadosYOrigenDePropuestaPorMCP(t *testing.T) {
	var seen []string
	s := restoSession(`{"reverts":3,"hours":24,"stopped":[{"agent":"bot","txs":[4,7],"since":"2026-12-23T10:00:00Z"}],"sources":[{"destination":"a/o","from":2,"to":5,"confirm_private":true}]}`, &seen)
	got, err := s.queueLimits(context.Background(), queueLimitsInput{Project: "a/b"})
	if err != nil || !strings.Contains(got, "@4 @7") || !strings.Contains(got, "bot") {
		t.Fatalf("frenados: %v %q", err, got)
	}
	seen = nil
	got, err = s.upstreamChanges(context.Background(), upstreamInput{Project: "a/b", Propose: true})
	if err != nil || len(seen) != 1 || seen[0] != "GET /api/v1/proposal-sources?source=a%2Fb" || !strings.Contains(got, "de @2 a @5") || !strings.Contains(got, "confirm_private") {
		t.Fatalf("origen: %v %v %q", err, seen, got)
	}
}
