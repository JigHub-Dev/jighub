-- +goose Up
-- El visto bueno de un @N que retira quien lo dio (review.WithdrawOK). La fila se queda como rastro y deja de contar.
ALTER TABLE land_reviews ADD COLUMN withdrawn_at timestamptz;

-- +goose Down
ALTER TABLE land_reviews DROP COLUMN withdrawn_at;
