package terminal

// Una sesión por servidor. Cada uno tiene su carpeta bajo servidores/ (su archivo o su entrada del llavero, su cerrojo y su
// aviso de versión), con el nombre sacado de su dirección. Una sesión solo se usa si es la de su carpeta: así el acceso de un
// jighub nunca sale hacia otro.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const carpetaServidores = "servidores"

func ranuraDe(base string) string {
	suma := sha256.Sum256([]byte(base))
	return hex.EncodeToString(suma[:16])
}

// de es la carpeta de la sesión de ese servidor, con su dirección ya en la forma única.
func (a almacen) de(base string) almacen {
	return almacen{filepath.Join(a.dir, carpetaServidores, ranuraDe(base))}
}

// raizPrivada rechaza una carpeta de sesiones que otras cuentas puedan abrir.
func (a almacen) raizPrivada() error {
	info, err := os.Stat(a.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fallo(salidaSesion, "No se pudo abrir "+a.dir+".")
	}
	return privado(info, a.dir, "700")
}

// leerPropia es leer, y además exige que la sesión sea la del servidor de esta carpeta.
func (a almacen) leerPropia() (sesion, error) {
	s, err := a.leer()
	if err == nil && ranuraDe(s.Servidor) != filepath.Base(a.dir) {
		return sesion{}, fallo(salidaSesion, "La sesión guardada en "+a.dir+" no es la de ese servidor: bórrala y vuelve a entrar.")
	}
	return s, err
}

// plazoSesionLeida es cuánto vale en este proceso una sesión ya leída. Es corto para que una orden que espera mucho vea
// que entretanto se entró con otra cuenta.
const plazoSesionLeida = 10 * time.Second

type sesionLeida struct {
	dir   string
	s     sesion
	hasta time.Time
}

func (p *peticion) recuerda(dir string, s sesion) {
	p.leida = &sesionLeida{dir: dir, s: s, hasta: p.e.Ahora().Add(plazoSesionLeida)}
}

type guardada struct {
	alm almacen
	s   sesion
	err error // lo guardado no se puede usar
}

// guardadas son las sesiones que hay, por dirección.
func (a almacen) guardadas() ([]guardada, error) {
	if err := a.raizPrivada(); err != nil {
		return nil, err
	}
	raiz := filepath.Join(a.dir, carpetaServidores)
	entradas, err := os.ReadDir(raiz)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fallo(salidaSesion, "No se pudo abrir "+raiz+".")
	}
	var hay []guardada
	for _, e := range entradas {
		if !e.IsDir() {
			continue
		}
		g := guardada{alm: almacen{filepath.Join(raiz, e.Name())}}
		g.s, g.err = g.alm.leerPropia()
		if !errors.Is(g.err, errSinSesion) {
			hay = append(hay, g)
		}
	}
	slices.SortFunc(hay, func(x, y guardada) int { return strings.Compare(x.s.Servidor, y.s.Servidor) })
	return hay, nil
}

// ranura elige de qué servidor es esta orden y devuelve su carpeta. Con varias sesiones y nada que decida, no se adivina.
func (p *peticion) ranura() (almacen, error) {
	if p.elegida != nil {
		return *p.elegida, nil
	}
	if err := p.alm.raizPrivada(); err != nil {
		return almacen{}, err
	}
	var alm almacen
	if v, ok := p.valores["servidor"]; ok {
		base, err := servidor(v)
		if err != nil {
			return almacen{}, err
		}
		p.destino, alm = base, p.alm.de(base)
	} else if base, err := p.servidorDeLaCarpeta(); err != nil {
		return almacen{}, err
	} else if base != "" {
		p.destino, alm = base, p.alm.de(base)
	} else {
		hay, err := p.alm.guardadas()
		if err != nil {
			return almacen{}, err
		}
		switch len(hay) {
		case 0:
			return almacen{}, errSinSesion
		case 1:
			alm = hay[0].alm
			if hay[0].err == nil {
				p.recuerda(alm.dir, hay[0].s)
			}
		default:
			var cuales []string
			for _, g := range hay {
				switch {
				case g.err == nil:
					cuales = append(cuales, g.s.Servidor)
				case g.s.Servidor != "":
					cuales = append(cuales, g.s.Servidor+p.tr(" (no se puede leer)"))
				default:
					cuales = append(cuales, g.alm.dir+p.tr(" (no se puede leer)"))
				}
			}
			return almacen{}, uso("Tienes sesión en varios jighub: " + strings.Join(cuales, ", ") + ". Di cuál con --servidor <dirección> o apunta el de esta carpeta con " +
				terminalid.Nombre + " servidor usar <dirección>.")
		}
	}
	p.elegida = &alm
	return alm, nil
}
