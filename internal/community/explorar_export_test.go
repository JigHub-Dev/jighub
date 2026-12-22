package community

// SetExploreExactForTest cambia hasta cuántos proyectos se ordenan con las cifras del momento.
func SetExploreExactForTest(n int) (restore func()) {
	old := exploreExact
	exploreExact = n
	return func() { exploreExact = old }
}
