package highlight

// Resaltar corre un lexer sobre texto ajeno: en el servidor lo hace el proceso pintor (internal/pintor). Si no puede, las
// líneas salen sin colorear.

import (
	"context"
	"strings"

	"jighub/internal/pintor"
)

// Lines resalta src según el nombre del archivo (y, si el nombre no basta, su contenido).
func Lines(ctx context.Context, name string, src []byte) Result {
	if !pintor.Active() || len(src) > MaxBytes {
		return linesHere(ctx, name, src)
	}
	return painted(ctx, "hl.lines", src, name, func() (Result, error) { return linesHere(ctx, name, src), nil })
}

// LinesLang resalta src con el lenguaje por su nombre («python», «r», «julia»), para código que no viene de un archivo
// (las celdas de un notebook). Si chroma no conoce el lenguaje, las líneas salen sin colorear.
func LinesLang(ctx context.Context, lang string, src []byte) Result {
	if !pintor.Active() || len(src) > MaxBytes || lang == "" {
		return linesLangHere(ctx, lang, src)
	}
	return painted(ctx, "hl.lang", src, lang, func() (Result, error) { return linesLangHere(ctx, lang, src), nil })
}

func painted(ctx context.Context, op string, src []byte, arg string, local func() (Result, error)) Result {
	out, err := pintor.Do(ctx, op, src, arg, local)
	if err != nil {
		return Result{Lines: escapeAll(strings.Split(Normalize(src), "\n")), Plain: true, Busy: true} // degradado: no se guarda arriba; el pintor ya recuerda los que fallan
	}
	return out
}

func init() {
	pintor.Register("hl.lines", func(src []byte, name string) (Result, error) { return linesHere(context.Background(), name, src), nil })
	pintor.Register("hl.lang", func(src []byte, lang string) (Result, error) {
		return linesLangHere(context.Background(), lang, src), nil
	})
}
