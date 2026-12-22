// Package blame guarda y entrega la autoría por línea de un archivo: qué @N introdujo cada línea. La atribución la calcula jig (`blame`,
// P4.2); aquí se guarda por versión en PostgreSQL (inmutable) y se comprime en tramos.
package blame

import "bytes"

// Run es un tramo de líneas consecutivas de un mismo @N. Start cuenta desde 1.
type Run struct {
	Start int    `json:"s"`
	Count int    `json:"n"`
	Tx    uint64 `json:"tx"`
}

// Runs comprime la autoría por línea en tramos.
func Runs(lineTx []uint64) []Run {
	var out []Run
	for i, tx := range lineTx {
		if n := len(out); n > 0 && out[n-1].Tx == tx {
			out[n-1].Count++
			continue
		}
		out = append(out, Run{Start: i + 1, Count: 1, Tx: tx})
	}
	return out
}

// Expand es la inversa de Runs para un archivo de n líneas; las líneas que ningún tramo cubre quedan en 0.
func Expand(runs []Run, n int) []uint64 {
	out := make([]uint64, n)
	for _, r := range runs {
		for i := r.Start - 1; i < r.Start-1+r.Count && i < n; i++ {
			if i >= 0 {
				out[i] = r.Tx
			}
		}
	}
	return out
}

// Realign pasa la autoría por línea de jig, que solo parte en "\n", a las líneas que pinta la vista de archivo, que también parte en un
// "\r" suelto (highlight.Normalize). Sin esto la cuenta no coincide y el archivo se queda sin autoría.
func Realign(lineTx []uint64, data []byte) []uint64 {
	if bytes.IndexByte(data, '\r') < 0 {
		return lineTx
	}
	out := make([]uint64, 0, len(lineTx))
	for _, tx := range lineTx {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		for range bytes.Count(bytes.TrimSuffix(line, []byte{'\r'}), []byte{'\r'}) + 1 {
			out = append(out, tx)
		}
	}
	return out
}
