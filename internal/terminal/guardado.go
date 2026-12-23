package terminal

// Las órdenes que dejan archivos en esta máquina: con --json dicen cuáles en un solo JSON, no en líneas sueltas.

import "encoding/json"

// archivoGuardado es un archivo de una bajada: dónde quedó, o por qué no quedó.
type archivoGuardado struct {
	Name   string `json:"name,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Error  string `json:"error,omitempty"`
}

// diSinJSON es di para lo que con --json va dentro de la respuesta o sobra.
func (p *peticion) diSinJSON(formato string, a ...any) {
	if !p.json() {
		p.di(formato, a...)
	}
}

// soltarJSON escribe con --json lo que se hizo en esta máquina; sin él no escribe nada.
func (p *peticion) soltarJSON(v any) error {
	if !p.json() {
		return nil
	}
	datos, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(struct{}) {})
}
