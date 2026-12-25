package symbols

// En qué función cae cada tramo de un diff, como hace git: se lee el archivo tal como queda y se añade a la cabecera la firma de
// la definición que envuelve el primer cambio y empieza antes de lo que se ve (docs/diseno/SIMBOLOS.md).

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"jighub/internal/difftext"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	hunkFiles = 40      // archivos que se leen de un diff
	hunkBytes = 4 << 20 // y bytes en total
	hunkTried = 50      // definiciones que se miran hacia atrás desde un tramo
	hunkLabel = 80      // letras de la firma que se escriben
)

// Enclosing dice, para un archivo, la definición que envuelve la línea line y empieza antes de la línea before; "" si ninguna.
func Enclosing(lang string, src []byte) func(before, line int) string {
	syms := slices.DeleteFunc(Extract(lang, src), func(s Symbol) bool { return s.Kind == KindVar || s.Kind == KindConst })
	slices.SortStableFunc(syms, func(a, b Symbol) int { return a.Line - b.Line })
	if len(syms) == 0 {
		return func(int, int) string { return "" }
	}
	end := Extender(lang, src)
	return func(before, line int) string {
		i := sort.Search(len(syms), func(i int) bool { return syms[i].Line >= before })
		for k := i - 1; k >= 0 && k >= i-hunkTried; k-- {
			if end(syms[k].Line) < line {
				continue
			}
			label := syms[k].Sig
			if label == "" {
				label = syms[k].Name
			}
			label = strings.Join(strings.Fields(label), " ")
			if utf8.RuneCountInString(label) > hunkLabel {
				label = string([]rune(label)[:hunkLabel]) + "…"
			}
			return label
		}
		return ""
	}
}

// HunkContext devuelve el texto de cada archivo del diff de @tx con su función en las cabeceras. Lo que no se puede leer o
// analizar sale como venía. Quien llama ya decidió que se puede ver el diff de esos archivos: solo se leen los que traen texto.
func (s *Service) HunkContext(ctx context.Context, p store.Project, tx uint64) func(jigd.FileDiff) string {
	files, spent := 0, 0
	return func(f jigd.FileDiff) string {
		lang := LangOf(f.Path)
		// En un alta o un borrado no hay nada antes de lo que se ve.
		if lang == "" || f.Op == "add" || f.Op == "delete" || !strings.Contains(f.Diff, "@@") || files >= hunkFiles || spent >= hunkBytes || ctx.Err() != nil {
			return f.Diff
		}
		files++
		read := s.JD.ReadFile
		if s.Contents != nil {
			read = s.Contents.ReadFile
		}
		data, info, err := read(ctx, p.JigdProject, tx, f.Path, MaxBytes)
		spent += len(data)
		if err != nil || info.Target != "" || info.Size > MaxBytes {
			return f.Diff
		}
		return difftext.WithContext(f.Diff, Enclosing(lang, data))
	}
}
