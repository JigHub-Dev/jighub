package web

import (
	"context"
	"log/slog"
	"strings"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Aviso antes de proteger una zona donde nadie más puede aprobar: lo que escriba la única persona que aprueba no lo aprueba nadie.

// protectionLines son las líneas de un jig.toml que protegen algo (`[approval]` y `[[approval.zones]]`).
func protectionLines(toml string) map[string]bool {
	out, in := map[string]bool{}, false
	for _, line := range strings.Split(toml, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "" || strings.HasPrefix(t, "#"):
		case strings.HasPrefix(t, "["):
			name, _, _ := strings.Cut(strings.TrimLeft(t, "["), "]")
			name = strings.TrimSpace(name)
			in = name == "approval" || strings.HasPrefix(name, "approval.")
		case in || strings.HasPrefix(t, "approval.") || strings.HasPrefix(t, "approval ="):
			if !strings.HasSuffix(strings.ReplaceAll(t, " ", ""), "=[]") {
				out[t] = true
			}
		}
	}
	return out
}

// addsProtection dice si el texto nuevo protege algo que el anterior no protegía.
func addsProtection(before, after string) bool {
	had := protectionLines(before)
	for line := range protectionLines(after) {
		if !had[line] {
			return true
		}
	}
	return false
}

// soleApprover dice si en el proyecto aprueba como mucho una persona. Si no se puede saber, no se avisa.
func (s *Server) soleApprover(ctx context.Context, p store.Project) bool {
	people, err := notify.AuthzDirectory{Q: s.q, A: s.authz}.Approvers(ctx, p)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo saber quién aprueba", "proyecto", p.Slug, "error", err)
		return false
	}
	return len(people) <= 1
}
