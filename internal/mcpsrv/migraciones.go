package mcpsrv

// Migrar desde otro sitio por MCP. Todo lo decide /api/v1 (project.settings, y que la pida una persona). Sin token del origen.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/migrate"
)

type migrateInput struct {
	Project  string   `json:"project" jsonschema:"org/proyecto, que ya existe"`
	Origin   string   `json:"origin" jsonschema:"github, gitlab, gitea o bitbucket"`
	Repo     string   `json:"repo" jsonschema:"repositorio público: dueño/repo o grupo/proyecto"`
	Server   string   `json:"server,omitempty" jsonschema:"instalación propia de GitLab, Gitea o Forgejo"`
	Pieces   []string `json:"pieces,omitempty" jsonschema:"labels, milestones, issues, releases, pulls, wiki (GitLab y Gitea); sin ellas, todas las del origen"`
	OpenOnly bool     `json:"open_only,omitempty" jsonschema:"true: sin los issues cerrados"`
	idemInput
}

type migrationStatusInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id,omitempty" jsonschema:"el de migrate_project; sin él, la más reciente"`
}

type migrationChangeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el de la migración"`
	Action  string `json:"action" jsonschema:"cancel o resume"`
}

func registerMigrations(srv *mcp.Server, s *session) {
	if migrate.Offered() { // JIGHUB_MIGRATE
		addCreate(srv, "migrate_project", "Migrar desde otro sitio", "Trae a un proyecto etiquetas, hitos, issues, versiones y pull requests de un repositorio público de otra forja (el código no: «jh subir» desde la máquina que lo tiene). En segundo plano (get_migration). Solo una persona. Hazlo solo si te lo pidieron. Pide project.settings.", s.migrateProject)
	}
	add(srv, "get_migration", "Estado de una migración", "Estado y resultado de una migración, y lo que aún apunta al origen (still_at_origin). Pide project.settings.", true, s.getMigration)
	add(srv, "change_migration", "Cancelar o reanudar una migración", "cancel para una migración en marcha (lo traído se queda); resume sigue una que falló. La pide una persona. Pide project.settings.", false, s.changeMigration)
}

func (s *session) migrateProject(ctx context.Context, in migrateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{"origin": in.Origin, "repo": in.Repo, "server": in.Server, "open_only": in.OpenOnly}
	if len(in.Pieces) > 0 {
		body["pieces"] = in.Pieces
	}
	return s.importAnswer(ctx, http.MethodPost, base+"/migrations", body)
}

func (s *session) getMigration(ctx context.Context, in migrationStatusInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := in.ID
	if id == "" {
		id = "latest"
	}
	return s.importAnswer(ctx, http.MethodGet, base+"/migrations/"+url.PathEscape(id), nil)
}

func (s *session) changeMigration(ctx context.Context, in migrationChangeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.ID == "" {
		return "", fmt.Errorf("di en «id» qué migración (get_migration la da)")
	}
	path := base + "/migrations/" + url.PathEscape(in.ID)
	switch in.Action {
	case "cancel":
		return s.importAnswer(ctx, http.MethodDelete, path, nil)
	case "resume":
		return s.importAnswer(ctx, http.MethodPost, path+"/resume", nil)
	}
	return "", fmt.Errorf("«action» es cancel o resume")
}
