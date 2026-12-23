package vbase

// PropForkTrunk es un tronco de un derivado, aparte de `principal`.
type PropForkTrunk struct {
	Name string
	Tip  uint64
}
