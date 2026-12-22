package web

import (
	"bytes"
	"context"

	"jighub/internal/store"
)

// Un PDF no se abre en la página: se reconoce y se ofrece para descargar. El visor del navegador no se pinta en un marco
// aislado, y fuera de él ejecutaría el JavaScript del archivo en el origen de la sesión (docs/diseno/TIPOS-DE-ARCHIVO.md).

// KindPDF es un archivo PDF.
const KindPDF FileKind = "pdf"

var pdfMagic = []byte("%PDF-")

// visorPDF mira solo el principio del archivo: un nombre .pdf que no lo es sigue por la vía corriente.
func (s *Server) visorPDF(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		return false
	}
	head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, int64(len(pdfMagic)))
	if err != nil || !bytes.HasPrefix(head, pdfMagic) {
		return false
	}
	vm.Kind, vm.BState = KindPDF, BlameNone
	vm.V.Meta = "PDF"
	s.fillAuthor(ctx, vm, p)
	return true
}
