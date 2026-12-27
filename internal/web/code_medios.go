package web

import (
	"bytes"
	"context"
	"path"
	"strings"
	"unicode/utf8"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Audio y vídeo se reproducen con el reproductor del navegador, leyendo de /crudo por tramos (Range). No hace falta JavaScript ni
// relajar la CSP (mismo origen, `default-src 'self'`), y el crudo sale con su tipo, `nosniff` y `sandbox`, así que un archivo
// que solo se llama como un vídeo no se ejecuta: el reproductor no lo abre y queda el enlace para descargarlo.

// videoExt son los vídeos que se sirven en línea (lo demás binario se descarga); los README reproducen los que admite md.
var videoExt = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".ogv": "video/ogg",
}

// audioExt son los audios que se sirven en línea. `.ts` no está: en un repositorio es TypeScript.
var audioExt = map[string]string{
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".flac": "audio/flac", ".m4a": "audio/mp4", ".aac": "audio/aac",
}

// mediaType dice el tipo de un nombre de audio o vídeo; ok es false si no es ninguno.
func mediaType(name string) (ct string, video, ok bool) {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok = videoExt[ext]; ok {
		return ct, true, true
	}
	ct, ok = audioExt[ext]
	return ct, false, ok
}

// mediaHeadBytes es lo que se mira para saber si lo que se llama como un audio o un vídeo es en realidad texto.
const mediaHeadBytes = 4 << 10

// textHead dice si el principio de un archivo se lee como texto (un puntero, una lista de reproducción, un archivo mal nombrado).
func textHead(head []byte) bool {
	// el corte puede partir un carácter: se quita lo que quede a medias, como mucho 3 bytes
	for i := 0; i < utf8.UTFMax-1 && len(head) > 0 && !utf8.Valid(head); i++ {
		head = head[:len(head)-1]
	}
	return utf8.Valid(head) && bytes.IndexByte(head, 0) < 0
}

func (s *Server) visorMedia(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	_, video, ok := mediaType(rel)
	if !ok {
		return false
	}
	head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, mediaHeadBytes)
	if err != nil || textHead(head) {
		return false
	}
	vm.Kind, vm.BState = vbase.KindMedia, vbase.BlameNone
	label, meta := textos.CodigoVerAudioDe, textos.CodigoVerAudio
	if video {
		label, meta = textos.CodigoVerVideoDe, textos.CodigoVerVideo
	}
	vm.V.Media = &vbase.MediaVM{Src: vm.L.Raw(rel), Label: label.T(ctx, vm.Name), Video: video}
	vm.V.Meta = meta.T(ctx) + " · " + strings.ToUpper(strings.TrimPrefix(path.Ext(rel), ".")) + " · " + idioma.Tamano(ctx, vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
