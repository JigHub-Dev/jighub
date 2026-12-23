package api

// IdempotencySkipped son las rutas que no usan la puerta común de Idempotency-Key, para comprobar desde fuera que existen.
func IdempotencySkipped() []string {
	out := []string{}
	for p := range idemSkip {
		out = append(out, p)
	}
	return out
}
