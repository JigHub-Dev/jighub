// Los caracteres que no se ven o que cambian el orden en que se lee una línea (controles de dirección, ancho cero, etiquetas).
// Es la misma tabla que internal/ocultos/ocultos.go, para lo que se pinta en el navegador (el diff): lo que cambie allí cambia aquí.
const BANDERA = 0x1f3f4

// de un vistazo: casi ninguna línea tiene algo que mirar
const SOSPECHA = /[\x00-\x08\x0b\x0e-\x1f\x7f-\x9f\xad\u034f\u115f\u1160\u180e\u200b-\u200d\u2028-\u202e\u2060-\u2064\u2066-\u206f\u3164\ufeff\uffa0\ufff9-\ufffb\u{e0000}-\u{e007f}\u{e0100}-\u{e01ef}]/u

function oculto(r, previo, bandera) {
  if (r < 0x20) return r !== 9 && r !== 10 && r !== 12 && r !== 13
  if (r < 0x7f) return false
  if (r <= 0x9f) return true
  if (r === 0x200c || r === 0x200d) return previo < 0x80 // entre emojis o en persa e hindi son parte del texto
  if (r >= 0xe0000 && r <= 0xe007f) return !bandera
  if (r >= 0xe0100 && r <= 0xe01ef) return previo < 0x2e80
  return SOSPECHA.test(String.fromCodePoint(r))
}

export const codigo = (r) => 'U+' + r.toString(16).toUpperCase().padStart(4, '0')

// parteOcultos parte un texto en trozos [texto, código]: código es '' en lo corriente. Juntos son siempre el texto.
export function parteOcultos(txt) {
  if (!SOSPECHA.test(txt)) return [[txt, '']]
  const out = []
  let desde = 0
  let en = 0
  let previo = 0
  let bandera = false
  for (const car of txt) {
    const r = car.codePointAt(0)
    // la marca de orden de bytes que abre una línea es la del archivo
    if (oculto(r, previo, bandera) && !(en === 0 && r === 0xfeff)) {
      if (en > desde) out.push([txt.slice(desde, en), ''])
      out.push([car, codigo(r)])
      desde = en + car.length
    }
    bandera = r === BANDERA || (bandera && r >= 0xe0020 && r <= 0xe007e)
    previo = r
    en += car.length
  }
  if (desde < txt.length) out.push([txt.slice(desde), ''])
  return out
}

// hayOcultos dice si el texto de un diff tiene alguno (las líneas de cabecera no estorban).
export const hayOcultos = (txt) => !!txt && SOSPECHA.test(txt) && txt.split('\n').some((l) => parteOcultos(l.slice(1)).some(([, c]) => c))
