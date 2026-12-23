-- +goose NO TRANSACTION
-- «¿Este hallazgo ya estaba en el informe anterior?» (ListAnalysisNewFindings y CountAnalysisSignalChanges) busca por
-- informe y huella: con analysis_finding_orden recorría todos los hallazgos del informe anterior por cada uno. La huella es un
-- SHA-256 en hexadecimal, cabe siempre. Y lo que se sigue de una cuenta se borra y se descarga por user_id.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS analysis_finding_huella;
CREATE INDEX CONCURRENTLY analysis_finding_huella ON analysis_finding (report_id, fingerprint);
DROP INDEX CONCURRENTLY IF EXISTS analysis_follow_user_idx;
CREATE INDEX CONCURRENTLY analysis_follow_user_idx ON analysis_follow (user_id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS analysis_follow_user_idx;
DROP INDEX CONCURRENTLY IF EXISTS analysis_finding_huella;
