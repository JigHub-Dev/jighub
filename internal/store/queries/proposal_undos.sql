-- «Deshacer #N» unida (internal/proposals/revertir.go). La leen también `RevertsOf` y `ListIssueLandLinks`
-- (issues.sql), `RevertsFrom` (despliegues.sql: «dónde está», la página del cambio) y `RevertedInRange` (versiones.sql).

-- name: AddProposalUndo :exec
INSERT INTO proposal_undos (proposal_id, project_id, tx, of_tx)
VALUES (sqlc.arg(proposal_id), sqlc.arg(project_id), sqlc.arg(tx), sqlc.arg(of_tx))
ON CONFLICT (proposal_id) DO NOTHING;

-- name: PurgeProposalUndos :exec
-- Al desligar de jig (accounts/identidad.go): esos @N hablan de otro proyecto.
DELETE FROM proposal_undos WHERE project_id = $1;
