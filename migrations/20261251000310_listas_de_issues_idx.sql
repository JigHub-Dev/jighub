-- +goose NO TRANSACTION
-- Dos índices para las listas y cuentas de issues. Todas descartan los proyectos con los issues apagados, y para saber cuáles
-- son recorrían `projects` entera: son pocos, el primero solo guarda esos. El segundo lleva a los asignados de un nombre
-- dentro de las organizaciones que se listan, sin pasar por los de las demás.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.

-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS projects_issues_off_idx;
CREATE INDEX CONCURRENTLY projects_issues_off_idx ON projects (id) WHERE issues_off;
DROP INDEX CONCURRENTLY IF EXISTS issue_assignees_name_key_org_idx;
CREATE INDEX CONCURRENTLY issue_assignees_name_key_org_idx ON issue_assignees (name_key, org_id, issue_id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS issue_assignees_name_key_org_idx;
DROP INDEX CONCURRENTLY IF EXISTS projects_issues_off_idx;
