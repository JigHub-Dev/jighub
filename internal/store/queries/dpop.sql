-- Anti-replay de las pruebas DPoP (internal/tokens/dpop.go).

-- name: UseDPoPProof :execrows
-- 0 filas insertadas es una prueba repetida: la clave primaria decide, también entre réplicas.
INSERT INTO dpop_proofs (key, expires_at) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING;

-- name: PurgeDPoPProofs :execrows
DELETE FROM dpop_proofs WHERE expires_at < now();
