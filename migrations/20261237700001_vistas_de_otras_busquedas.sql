-- +goose Up
-- Las búsquedas guardadas de la cuenta dejan de ser solo de issues: también de discusiones y de proyectos (Explorar).
-- jighub:compatible: la versión anterior no nombra la columna; lo que ella guarde queda como de issues.
ALTER TABLE user_issue_views ADD COLUMN kind text NOT NULL DEFAULT 'issues' CHECK (kind IN ('issues', 'discusiones', 'proyectos'));

-- +goose Down
DELETE FROM user_issue_views WHERE kind <> 'issues';
ALTER TABLE user_issue_views DROP COLUMN kind;
