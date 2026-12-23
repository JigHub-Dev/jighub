package vcodigo

import (
	"jighub/internal/junit"
	"jighub/internal/web/vistas/vbase"
	"path"
	"strings"
)

const (
	MaxPeekText  = 1 << 20
	MaxPeekImage = 10 << 20
)

// canPeek dice si vale la pena ofrecer «Ver»: un texto pequeño, una imagen o un comprimido del que listar el contenido.
func CanPeek(name string, size int64) bool {
	if ArchiveFormat(name) != "" {
		return size <= vbase.MaxArchiveBytes
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return size <= MaxPeekImage
	case ".gz", ".xz", ".zst", ".7z", ".exe", ".bin", ".so", ".dylib", ".wasm", ".pdf", ".mp4", ".webm":
		return false
	}
	return size <= MaxPeekText
}

// PeekVM es la página de un archivo de una ejecución.
type PeekVM struct {
	Page           vbase.Page
	Name, Size     string
	Back, Download string
	Image          string // dirección de la imagen, si lo es
	Text           string // HTML del texto, ya escapado y numerado
	Report         *junit.Report
	SARIF          *PeekSARIF
	Coverage       *PeekCoverage
	Archive        *vbase.ArchiveVM // contenido de un zip o un tar
	Markdown       string           // un informe en markdown, ya pintado y saneado
	JSON           *vbase.FileVM    // un JSON formateado entero, con el visor del código
	Code           vbase.CodeLinks  // para enlazar al código del @N de la ejecución
	Reason         string           // por qué no se ve
}
