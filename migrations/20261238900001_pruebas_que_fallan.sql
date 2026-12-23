-- +goose Up
-- Para las pruebas inestables solo se miran las que alguna vez no pasaron (internal/testresults).
CREATE INDEX test_case_fallos ON test_case (project_id, key) WHERE status <= 2;

-- +goose Down
DROP INDEX test_case_fallos;
