package vbase

import (
	"jighub/internal/vistazo"
	"strconv"
)

// vistaTitle es el título de un panel con cuántas cosas lleva.
func vistaTitle(title string, n int) string { return title + " (" + strconv.Itoa(n) + ")" }

// vistaPill dice el color y el icono de la marca de cada clase; el texto de la marca es el que dice la clase.
func vistaPill(k vistazo.Kind) (kind, icon string) {
	switch k {
	case vistazo.Question:
		return "accion", "message-square"
	case vistazo.Approval:
		return "accion", "shield-check"
	case vistazo.HeldChange:
		return "accion", "undo-2"
	case vistazo.Deployment:
		return "accion", "globe"
	case vistazo.Task:
		return "accion", "clipboard-check"
	case vistazo.Limit:
		return "accion", "circle-pause"
	case vistazo.Budget:
		return "accion", "circle-pause"
	case vistazo.Red:
		return "peligro", "triangle-alert"
	case vistazo.Conflict:
		return "aviso", "git-merge"
	case vistazo.CheckFailed:
		return "peligro", "circle-x"
	case vistazo.Refused:
		return "aviso", "ban"
	case vistazo.Blocked:
		return "aviso", "octagon-alert"
	case vistazo.Cut:
		return "aviso", "triangle-alert"
	case vistazo.Alert:
		return "aviso", "triangle-alert"
	case vistazo.SaysStuck:
		return "aviso", "octagon-alert"
	case vistazo.NoSignal:
		return "neutro", "circle-dashed"
	}
	return "aviso", "clock"
}
