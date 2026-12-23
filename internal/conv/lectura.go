package conv

import (
	"context"
	"errors"
	"regexp"

	"jighub/internal/md"
)

// reading es lo que el pintor leyó de los textos de una escritura, antes de abrir la transacción: dentro no se le espera y, si
// no se pudo leer (md.ErrUnavailable), no se escribe nada y lo que había se queda como estaba.
type reading struct {
	ctx  context.Context // de quién son los huecos del pintor
	toks map[string][]md.Token
}

func read(ctx context.Context, texts ...string) (*reading, error) {
	r := &reading{ctx, map[string][]md.Token{}}
	for _, t := range texts {
		if _, err := r.of(t); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// CheckText lee por adelantado un texto tal como se va a guardar (recortado, ver SetDescription): quien crea algo y después le
// pone la descripción lo llama antes de crear nada.
func CheckText(ctx context.Context, body string) error {
	_, err := md.Tokens(ctx, []byte(trimBody(body)))
	return err
}

// before lee el texto que se va a reemplazar. Si es el propio texto el que no se puede leer, cuenta como sin referencias: si
// no, no se podría corregir ni vaciar.
func (r *reading) before(text string) error {
	_, err := r.of(text)
	if errors.Is(err, md.ErrUnreadable) {
		r.toks[text] = nil
		return nil
	}
	return err
}

// of son las referencias de un texto. El que no se leyó antes (cambió entretanto) se lee ahora; un fallo deshace la escritura.
func (r *reading) of(text string) ([]md.Token, error) {
	if t, ok := r.toks[text]; ok {
		return t, nil
	}
	t, err := md.Tokens(r.ctx, []byte(text))
	if err != nil {
		return nil, err
	}
	r.toks[text] = t
	return t, nil
}

func (r *reading) set(text string) (map[string]bool, error) {
	toks, err := r.of(text)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, t := range toks {
		if !(t.Kind == md.TokMention && t.Quoted) { // citada no avisó: ni cubre el aviso de respuesta ni cuenta como ya avisada
			m[t.Key()] = true
		}
	}
	return m, nil
}

// shortRef es una referencia como se guarda en un evento «linked»: «@12», «#7», «proyecto#7», «org/proyecto@3».
var shortRef = regexp.MustCompile(`^(?:(?:([a-z0-9](?:[a-z0-9._-]*[a-z0-9])?)/)?([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?))?[#@][0-9]{1,12}$`)

const maxShortRef = 200

// parseShortRef lee la referencia sin el pintor: lo que se enseña a cada cual no depende de la carga. ok es false si no es una.
func parseShortRef(s string) (org, project string, ok bool) {
	if len(s) > maxShortRef {
		return "", "", false
	}
	m := shortRef.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
