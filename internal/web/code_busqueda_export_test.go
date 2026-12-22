package web

import "time"

// SetTextIndexBudget cambia cuánto espera una petición a indexar un @N (para probar el estado «indexando»); devuelve cómo restaurarlo.
func SetTextIndexBudget(d time.Duration) func() {
	old := textIndexBudget
	textIndexBudget = d
	return func() { textIndexBudget = old }
}
