-- +goose Up
-- Cuántos elementos caben en una columna de un tablero antes de avisar. Nulo: sin límite. No bloquea nada.
ALTER TABLE board_options ADD COLUMN item_limit integer CHECK (item_limit BETWEEN 1 AND 999);
ALTER TABLE board_iterations ADD COLUMN item_limit integer CHECK (item_limit BETWEEN 1 AND 999);

-- +goose Down
ALTER TABLE board_iterations DROP COLUMN item_limit;
ALTER TABLE board_options DROP COLUMN item_limit;
