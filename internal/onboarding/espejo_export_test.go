package onboarding

// SetMirrorBatch cambia cuántas confirmaciones lleva cada `git_push`; solo para pruebas sin t.Parallel.
func SetMirrorBatch(n int) (restore func()) {
	before := mirrorBatch
	mirrorBatch = n
	return func() { mirrorBatch = before }
}
