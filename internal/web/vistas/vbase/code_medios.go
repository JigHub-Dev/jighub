package vbase

// KindMedia es un audio o un vídeo.
const KindMedia FileKind = "medio"

// MediaVM es el reproductor de un archivo.
type MediaVM struct {
	Src   string
	Label string
	Video bool
}
