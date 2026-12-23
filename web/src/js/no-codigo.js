// Qué trozos de cada línea de un diff no son código (comentarios, cadenas, la línea `package`), para no enlazar nombres ahí.
// Las reglas son las de internal/symbols/mask.go, pero por bloque @@ y por lado, porque el diff no trae el archivo entero.
// Ante la duda se excluye. Se escapa (y se enlaza) lo que empezó antes del bloque sin dejar señal: un `/*` sin `*` al margen
// que tampoco se cierra en él, una cadena de varias líneas que viene de antes, un heredoc.

const C = { linea: ['//'], bloque: true, comillas: `"'`, multi: '' }
const GO = { ...C, multi: '`', sinEscape: '`', paquete: true }
const JS = { ...C, multi: '`' }
const ALMOHADILLA = { linea: ['#'], comillas: `"'`, multi: '' }
const REGLAS = {
  go: GO, templ: GO, javascript: JS, typescript: JS, c: C, cpp: C,
  java: { ...C, triple: true, paquete: true },
  csharp: { ...C, triple: true },
  kotlin: { ...C, triple: true, anida: true, paquete: true },
  swift: { ...C, triple: true, anida: true },
  rust: { ...C, comillas: '"', multi: '"', anida: true, rust: true },
  php: { ...C, linea: ['//', '#'] },
  python: { ...ALMOHADILLA, triple: true },
  ruby: ALMOHADILLA,
  shell: { ...ALMOHADILLA, palabra: true },
}

// La isla no pinta más de 2000 unidades de una línea: de ahí en adelante no se guarda nada.
const TOPE = 2000
const CRUDA = /(?<![\p{L}\p{N}_$])b?r(#*)"/uy
const LETRA = /'(?:\\[^'\n]{1,10}|[^\\'])'/uy

// cierra avanza dentro de un comentario o cadena abiertos (st) y devuelve [dónde sigue, estado que queda].
function cierra(t, i, st) {
  let prof = st.prof
  while (i < t.length) {
    if (st.escape && t[i] === '\\') i += 2
    else if (st.abre && t.startsWith(st.abre, i)) (prof++, (i += st.abre.length))
    else if (t.startsWith(st.fin, i)) {
      i += st.fin.length
      if (--prof === 0) return [i, null]
    } else i++
  }
  // una cadena de una sola línea solo sigue en la siguiente si acaba en «\»
  if (st.corta && i === t.length) return [i, null]
  return [i, prof === st.prof ? st : { ...st, prof }]
}

// linea recorre una línea con el estado que trae. Devuelve [huecos, estado, suelto]: huecos son pares desde, hasta seguidos;
// suelto dice que aquí se cerró un comentario que no se había visto abrir.
function linea(t, st, r) {
  const h = []
  const hueco = (a, b) => a < TOPE && h.push(a, b)
  let i = 0, suelto = false
  if (!st) {
    if ((r.paquete && /^\s*package\s/.test(t)) || (r.bloque && /^\s*\*(\s|$)/.test(t) && !t.includes('*/'))) return [[0, TOPE], null, false]
  } else {
    ;[i, st] = cierra(t, 0, st)
    hueco(0, i)
  }
  const abre = (desde, largo, nuevo) => {
    ;[i, st] = cierra(t, desde + largo, { prof: 1, ...nuevo })
    hueco(desde, i)
  }
  while (i < t.length) {
    const c = t[i]
    if (r.linea.some((l) => t.startsWith(l, i)) && !(r.palabra && i > 0 && !' \t;(|&'.includes(t[i - 1]))) {
      hueco(i, t.length)
      break
    }
    if (r.bloque && t.startsWith('/*', i)) {
      abre(i, 2, { fin: '*/', abre: r.anida ? '/*' : '' })
      continue
    }
    if (r.bloque && t.startsWith('*/', i)) {
      h.length = 0
      hueco(0, i + 2)
      suelto = true
      i += 2
      continue
    }
    if (r.rust && (c === 'r' || c === 'b')) {
      CRUDA.lastIndex = i
      const m = CRUDA.exec(t)
      if (m) {
        abre(i, m[0].length, { fin: '"' + m[1] })
        continue
      }
    }
    if (r.rust && c === "'") {
      LETRA.lastIndex = i
      const m = LETRA.exec(t)
      if (m) hueco(i, i + m[0].length)
      i += m ? m[0].length : 1 // sin cierre es un lifetime
      continue
    }
    if (r.triple && (c === '"' || c === "'") && t.startsWith(c + c + c, i)) {
      abre(i, 3, { fin: c + c + c, escape: true })
      continue
    }
    if (r.comillas.includes(c) || r.multi.includes(c)) {
      abre(i, 1, { fin: c, escape: c !== r.sinEscape, corta: !r.multi.includes(c) })
      continue
    }
    i++
  }
  return [h, st, suelto]
}

// noCodigo lee una vez el diff unificado de un archivo. Devuelve, en la posición de cada línea de diff.split('\n') que tiene
// algo que no es código, sus huecos; las demás quedan sin nada.
export function noCodigo(diff, lang) {
  const r = REGLAS[lang] || C
  const out = []
  // cada lado es un trozo seguido del archivo: lleva su estado y las líneas suyas desde el último comentario suelto
  let nuevo, viejo
  const reinicia = () => ((nuevo = { st: null, vistas: [] }), (viejo = { st: null, vistas: [] }))
  const pasa = (lado, t, pos) => {
    const [h, st, suelto] = linea(t, lado.st, r)
    lado.st = st
    if (suelto) {
      // lo anterior del bloque estaba dentro del comentario
      for (const p of lado.vistas) out[p] = [0, TOPE]
      lado.vistas = []
    }
    if (pos < 0) return // una línea de contexto, vista por el lado viejo: ya la anotó el nuevo
    lado.vistas.push(pos)
    if (h.length) out[pos] = h
  }
  let dentro = false
  diff.split('\n').forEach((l, pos) => {
    if (l.startsWith('@@')) return void ((dentro = true), reinicia())
    if (!dentro) return
    const t = l.slice(1).replace(/\r$/, '')
    if (l[0] === '+') pasa(nuevo, t, pos)
    else if (l[0] === '-') pasa(viejo, t, pos)
    else if (l[0] === ' ') (pasa(nuevo, t, pos), pasa(viejo, t, -1))
  })
  return out
}

// enCodigo dice, para posiciones que llegan en orden, si caen fuera de los huecos de una línea.
export function enCodigo(huecos) {
  let j = 0
  return (p) => {
    if (!huecos) return true
    while (j < huecos.length && huecos[j + 1] <= p) j += 2
    return !(j < huecos.length && huecos[j] <= p)
  }
}
