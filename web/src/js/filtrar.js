import { RIESGOS } from './resumen.js'

// El cuadro «Filtrar archivos» del diff: texto de la ruta y, además, por tipo, estado y señal de riesgo (del resumen). Todo lo escrito tiene que cumplirse y
// un «-» delante le da la vuelta. «ext:go» (o «*.go»), «es:nuevo|borrado|modificado|renombrado|generado|prueba|binario|visto»
// y «es:sin-ver»; «-vendor/» quita una carpeta; y, con el resumen de revisión, «riesgo:zona|sin-pruebas|…» y «dueño:@equipo» (CODEOWNERS). Sin DOM.

const PRUEBA = /(^|\/)(tests?|__tests__|testdata|spec)\/|(_test\.(go|py|rb|exs?)|_spec\.rb|\.(test|spec)\.[cm]?[jt]sx?|Tests?\.(java|kt|cs|swift))$|(^|\/)test_[^/]*\.py$/

const OP = { nuevo: 'add', borrado: 'delete', modificado: 'modify', renombrado: 'rename' }

const ES = {
  generado: (f) => !!f.generated,
  prueba: (f) => PRUEBA.test(f.path),
  binario: (f) => !!f.binary,
  visto: (f, visto) => visto,
  'sin-ver': (f, visto) => !visto,
}
for (const [palabra, op] of Object.entries(OP)) ES[palabra] = (f) => f.op === op

function termino(t) {
  if (t.startsWith('riesgo:')) {
    const q = t.slice(7)
    return (f, visto, dicho) => (dicho?.risks || []).some((r) => (RIESGOS[r]?.[0] || r).startsWith(q))
  }
  const de = /^(dueño|dueno):@?(.*)$/.exec(t)
  if (de) return (f, visto, dicho) => (dicho?.owners || []).some((o) => o.toLowerCase().replace(/^@/, '').includes(de[2]))
  if (t.startsWith('es:')) {
    const q = t.slice(3)
    // A medio escribir («es:», «es:nue») no se vacía la lista: vale cualquier estado que empiece así.
    const hay = Object.hasOwn(ES, q) ? [ES[q]] : Object.keys(ES).filter((k) => k.startsWith(q)).map((k) => ES[k])
    return (f, visto) => hay.some((e) => e(f, visto))
  }
  const ext = t.startsWith('ext:') ? t.slice(4).replace(/^\./, '') : /^\*\.[^/]+$/.test(t) ? t.slice(2) : null
  if (ext !== null) return (f) => !ext || f.path.toLowerCase().endsWith('.' + ext)
  return (f) => f.path.toLowerCase().includes(t)
}

// filtrar(texto) da la función (archivo, visto, lo que el resumen dice de él) => entra o no.
// pideResumen(texto): si lo escrito necesita el resumen de revisión.
export const pideResumen = (texto) => /(^|\s)-?(riesgo|dueño|dueno):/i.test(texto)

export function filtrar(texto) {
  const ts = texto.toLowerCase().split(/\s+/).filter(Boolean).map((t) => {
    // Un guion suelto delante de un nombre es parte del nombre; delante de un calificador o de una ruta, niega.
    const no = t.length > 1 && t.startsWith('-') && /^-(es:|ext:|riesgo:|due[ñn]o:|\*\.|[^/]*\/)/.test(t)
    const cumple = termino(no ? t.slice(1) : t)
    return no ? (f, visto, dicho) => !cumple(f, visto, dicho) : cumple
  })
  return (f, visto = false, dicho) => ts.every((c) => c(f, visto, dicho))
}
