package jigd

import "strings"

// Blocked es por qué la punta no puede tener verde (`blocked` de `verify_status`). Why llega como jig lo guarda, en español.
type Blocked struct {
	Tip uint64 `json:"tip"`
	Why string `json:"why"`
}

// sinVerdeNunca es como empieza el motivo que jig da cuando las pruebas fallan y nunca hubo un verde. Un jig anterior no da
// ninguno así, y los demás motivos de `blocked` no son este caso.
const sinVerdeNunca = "nunca hubo un @verde"

// neverGreen: la punta está en rojo y nunca hubo un punto bueno, así que jig no abre incidente, ni culpa ni revierte a nadie.
// Es la única regla para todas las pantallas; con un verde, aunque sea viejo, manda lo de siempre.
func neverGreen(enabled bool, green *GreenMark, b *Blocked) bool {
	return enabled && green == nil && b != nil && strings.HasPrefix(b.Why, sinVerdeNunca)
}

// NeverGreen dice si las pruebas fallan y nunca hubo verde.
func (v VerifyStatus) NeverGreen() bool { return neverGreen(v.Enabled, v.Green, v.Blocked) }

// NeverGreen dice si las pruebas fallan y nunca hubo verde.
func (v VerifyFull) NeverGreen() bool { return neverGreen(v.Enabled, v.Green, v.Blocked) }
