// Package issueload mete en un proyecto el archivo de issues que exportó otra instalación de jighub (internal/issueexport). El
// archivo es de fuera y hostil: nada de lo que dice se cree sin mirarlo.
package issueload

// Las referencias de un texto del origen. `#12` y `@7` solo siguen enlazando si aquí son lo mismo: el issue va en el archivo, o
// el @7 de este tronco es el mismo cambio. Todo lo demás (otros proyectos, menciones) sale como texto: no enlaza, no avisa a
// nadie y nada lo lee como una orden.

import (
	"context"
	"errors"
	"strings"
	"time"

	"jighub/internal/md"
)

// refs dice qué referencias del origen valen en el destino.
type refs struct {
	org, project string            // del origen, para reconocer `proyecto#12` y `org/proyecto#12` como propias
	item         func(uint64) bool // ese número es un issue del archivo
	land         func(uint64) bool // el @N de aquí es el mismo cambio que allí
}

// own dice si t nombra el proyecto que se exportó.
func (r refs) own(t md.Token) bool {
	if t.Project == "" {
		return t.Org == ""
	}
	return strings.EqualFold(t.Project, r.project) && (t.Org == "" || strings.EqualFold(t.Org, r.org))
}

// keeps dice si t puede seguir siendo una referencia.
func (r refs) keeps(t md.Token) bool {
	switch t.Kind {
	case md.TokMarker: // `@verde` no apunta a nadie
		return true
	case md.TokItem:
		return r.own(t) && r.item(t.Num)
	case md.TokLand:
		return r.own(t) && r.land(t.Num)
	}
	return false
}

// pass reescribe src una vez: a lo propio que vale le quita el prefijo, y delante de la marca de lo demás pone una barra.
func (r refs) pass(src string, found []md.Located) (out string, escaped int) {
	var b strings.Builder
	prev := 0
	for _, f := range found {
		mark := strings.IndexAny(f.Token.Raw, "#@")
		if mark < 0 || f.At < prev || f.At+len(f.Token.Raw) > len(src) || src[f.At:f.At+len(f.Token.Raw)] != f.Token.Raw {
			continue // no cuadra: la comprobación de después lo ve
		}
		switch {
		case r.keeps(f.Token):
			if f.Token.Kind == md.TokMarker || mark == 0 {
				continue
			}
			b.WriteString(src[prev:f.At])
			prev = f.At + mark // sin `proyecto`
		default:
			b.WriteString(src[prev : f.At+mark])
			b.WriteByte('\\')
			prev = f.At + mark
			escaped++
		}
	}
	b.WriteString(src[prev:])
	return b.String(), escaped
}

// locateTries son las veces que se repite una lectura que no encontró hueco: algo más de medio minuto en total.
const locateTries = 12

// locate es md.Locate esperando a que el pintor pueda: un archivo tiene miles de textos, y uno que llegue con él ocupado no debe
// tirar todo lo demás. Un texto que no se puede leer (md.ErrUnreadable) no se repite.
func locate(ctx context.Context, src string) ([]md.Located, error) {
	wait := 100 * time.Millisecond
	for try := 1; ; try++ {
		found, err := md.Locate(ctx, src)
		if err == nil || errors.Is(err, md.ErrUnreadable) || try == locateTries {
			return found, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 5*time.Second)
	}
}

// stray dice si en src queda alguna referencia que no vale.
func (r refs) stray(ctx context.Context, src string) (bool, error) {
	found, err := locate(ctx, src)
	if err != nil {
		return false, err
	}
	for _, f := range found {
		if !r.keeps(f.Token) {
			return true, nil
		}
	}
	return false, nil
}

// rewrite deja src listo para guardarlo aquí y dice cuántas referencias quedaron como texto. Comprueba el resultado: si algún
// texto retorcido sigue enlazando algo que no vale, va entero como bloque de código, donde nada enlaza.
func (r refs) rewrite(ctx context.Context, src string) (string, int, error) {
	found, err := locate(ctx, src)
	if err != nil || len(found) == 0 {
		return src, 0, err
	}
	out, n := r.pass(src, found)
	left, err := r.stray(ctx, out)
	if err != nil {
		return "", 0, err
	}
	if left {
		return fenced(src), len(found), nil
	}
	return out, n, nil
}

// fenced mete src en un bloque de código con una valla más larga que cualquiera de dentro.
func fenced(src string) string {
	longest, run := 2, 0
	for _, c := range src {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	return fence + "text\n" + src + "\n" + fence
}
