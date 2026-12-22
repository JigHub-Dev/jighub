-- +goose Up
-- Marcas del reparto de cada evento: a quién ya se le dejó su aviso (su id), si ya salió hacia los webhooks («eventos») y si
-- el asunto se cerró antes de repartirlo («cerrado»). Con ellas el trabajo que reparte se puede repetir sin duplicar nada.
CREATE TABLE event_marks (
    event_id bigint NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    mark     text NOT NULL,
    PRIMARY KEY (event_id, mark)
);

-- +goose Down
DROP TABLE event_marks;
