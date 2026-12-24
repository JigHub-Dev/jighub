package jigd

import "time"

// Presence son los campos que P16 (§4.3) añade a cada fila de `folders` y `board`; un jigd sin ellos los deja en cero. La
// presencia no tiene carpeta ni fotos: la mantiene un latido por máquina.
type Presence struct {
	ID             string  `json:"id"`
	Parent         *string `json:"parent"`           // `id` del padre
	SinceMs        int64   `json:"since_ms"`         // primer anuncio
	SeenMs         int64   `json:"seen_ms"`          // último latido
	ActiveMs       int64   `json:"active_ms"`        // último hook del agente
	RunningSinceMs *int64  `json:"running_since_ms"` // comando en marcha
	Expired        bool    `json:"expired"`          // 15 min sin latido: sin señal, no terminado
	OmittedPaths   int     `json:"omitted_paths"`
	Base           uint64  `json:"base"` // @N sobre el que trabaja
}

// Reported dice si la fila trae presencia; si no, el estado sale de las fotos.
func (p Presence) Reported() bool { return p.ActiveMs > 0 }

// Idle es cuánto lleva sin actividad. Con un comando en marcha (compila, prueba) o sin señal no se puede decir que esté parado.
func (p Presence) Idle(nowMs int64) time.Duration {
	if !p.Reported() || p.Expired || p.RunningSinceMs != nil {
		return 0
	}
	return time.Duration(max(nowMs-p.ActiveMs, 0)) * time.Millisecond
}

// fromPresence completa una fila de P16 que ya no trae carpeta: se reconoce por su `id` y está ocupada mientras exista.
func (f *Folder) fromPresence() {
	if f.ID == "" || f.Folder != "" {
		return
	}
	// jig no manda `active_ms` en estas filas: la última señal que hay es el latido.
	if !f.Reported() {
		f.ActiveMs = f.SeenMs
	}
	f.BaseTx = f.Base
	// La presencia no cuenta el borrador: son las rutas que anuncia más las que omite.
	if f.DraftTotal == 0 {
		f.DraftTotal = len(f.Paths) + f.OmittedPaths
	}
	f.Folder, f.State, f.ParentFolder, f.BusySinceMs = f.ID, "busy", f.Parent, f.SinceMs
}
