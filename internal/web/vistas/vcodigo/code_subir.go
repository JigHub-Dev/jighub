package vcodigo

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// UploadLimits es cuánto admite una subida para quien mira.
type UploadLimits struct {
	Files     int   `json:"files"`
	Bytes     int64 `json:"bytes"`
	FileBytes int64 `json:"file_bytes"`
}

// Phrase dice los topes antes de subir, en español.
func (l UploadLimits) Phrase() string { return l.PhraseIn(textos.EntregaAES()) }

// PhraseIn es Phrase en el idioma de ctx.
func (l UploadLimits) PhraseIn(ctx context.Context) string {
	if l.FileBytes >= l.Bytes {
		return textos.EntregaAHastaTotal.T(ctx, l.Files, idioma.Tamano(ctx, l.Bytes))
	}
	return textos.EntregaAHastaCadaUno.T(ctx, l.Files, idioma.Tamano(ctx, l.Bytes), idioma.Tamano(ctx, l.FileBytes))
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
func (vm UploadVM) Heading(ctx context.Context) string {
	if vm.Dir != "" {
		return textos.EntregaASubirArchivosA.T(ctx, vm.Dir)
	}
	return textos.EntregaASubirArchivos.T(ctx)
}

func (vm UploadVM) SaveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.EntregaASubirAlTronco.T(ctx)
	}
	return textos.EntregaAProponerSubida.T(ctx)
}

func (vm UploadVM) MotiveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.EntregaAMotivoCambio.T(ctx)
	}
	return textos.EntregaATituloPropuesta.T(ctx)
}
