package tapado

import (
	"crypto/sha256"
	"sync"
)

// Lo ya revisado no se revisa otra vez: el resultado de un texto solo depende del texto y del detector, que va en el programa.
// Se guarda por la huella del texto (nunca el original: una clave no queda en memoria por esto), con tope, en dos tandas: al
// llenarse la nueva se suelta la vieja. Un detector nuevo (Registrar) empieza de cero.
const (
	memoTope  = 4 << 20  // bytes por tanda
	memoTexto = 64 << 10 // un texto más largo no se guarda
	memoFicha = 96       // lo que ocupa una entrada sin su texto tapado
)

type revisado struct {
	tapado  string
	cambiar bool // falso: el texto va como está y no se guarda copia
}

var memo struct {
	sync.Mutex
	nueva, vieja map[[sha256.Size]byte]revisado
	bytes        int
}

func olvidar() {
	memo.Lock()
	defer memo.Unlock()
	memo.nueva, memo.vieja, memo.bytes = nil, nil, 0
}

func guardar(huella [sha256.Size]byte, r revisado) {
	if memo.bytes+memoFicha+len(r.tapado) > memoTope || memo.nueva == nil {
		memo.nueva, memo.vieja, memo.bytes = map[[sha256.Size]byte]revisado{}, memo.nueva, 0
	}
	memo.nueva[huella] = r
	memo.bytes += memoFicha + len(r.tapado)
}

func revisar(s string) string {
	if len(s) > memoTexto {
		return detector(s)
	}
	huella := sha256.Sum256([]byte(s))
	memo.Lock()
	r, ok := memo.nueva[huella]
	if !ok {
		if r, ok = memo.vieja[huella]; ok {
			guardar(huella, r)
		}
	}
	memo.Unlock()
	if !ok {
		t := detector(s)
		if t != s {
			r = revisado{tapado: t, cambiar: true}
		}
		memo.Lock()
		guardar(huella, r)
		memo.Unlock()
	}
	if r.cambiar {
		return r.tapado
	}
	return s
}
