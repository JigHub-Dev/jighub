package vcodigo

import (
	"fmt"
	"jighub/internal/web/vistas/vbase"
)

// UploadLimits es cuánto admite una subida para quien mira.
type UploadLimits struct {
	Files     int   `json:"files"`
	Bytes     int64 `json:"bytes"`
	FileBytes int64 `json:"file_bytes"`
}

// Phrase dice los topes antes de subir.
func (l UploadLimits) Phrase() string {
	if l.FileBytes >= l.Bytes {
		return fmt.Sprintf("Hasta %d archivos y %s en total.", l.Files, vbase.HumanSize(l.Bytes))
	}
	return fmt.Sprintf("Hasta %d archivos y %s en total; cada archivo, hasta %s.", l.Files, vbase.HumanSize(l.Bytes), vbase.HumanSize(l.FileBytes))
}

// UploadVM es la página de subir.
type UploadVM struct {
	vbase.Page
	Action      string
	ReviewURL   string
	BackHref    string
	Dir         string
	Direct      bool
	Base        uint64 // la punta al pintar: sin JavaScript, confirmar un reemplazo dice contra qué @N
	Empty       bool   // el proyecto aún no tiene archivos
	Limits      UploadLimits
	Motive      string
	Notes       string
	Alert       string
	Problems    []UploadProblem
	NeedReplace []string // rutas que ya existen y hay que confirmar
	NeedSecret  []string // rutas que parecen secretos y hay que confirmar
}

// Heading es el encabezado de la página.
func (vm UploadVM) Heading() string {
	if vm.Dir != "" {
		return "Subir archivos a " + vm.Dir + "/"
	}
	return "Subir archivos"
}

func (vm UploadVM) SaveLabel() string {
	if vm.Direct {
		return "Subir al tronco"
	}
	return "Proponer la subida"
}

func (vm UploadVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}
