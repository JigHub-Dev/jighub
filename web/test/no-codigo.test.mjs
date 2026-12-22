import { test } from 'node:test'
import assert from 'node:assert/strict'
import { noCodigo, enCodigo } from '../src/js/no-codigo.js'

// las palabras `x` de cada línea del diff que quedan en código
function enlazadas(lang, lineas, bloque = '@@ -1 +1 @@') {
  const diff = ['--- a/f', '+++ b/f', bloque, ...lineas].join('\n')
  const h = noCodigo(diff, lang)
  return lineas.map((l, n) => {
    const t = l.slice(1)
    const codigo = enCodigo(h[n + 3])
    return [...t.matchAll(/\bx\w*/g)].filter((m) => codigo(m.index)).map((m) => m[0])
  })
}

test('Go: comentarios, cadenas, runas, crudas y package fuera', () => {
  assert.deepEqual(
    enlazadas('go', [' package xmain', '+x1 := "x2 \\" x3" + x4 // x5', "+x6('\"', x7) /* x8 */ x9", '+y := `x10 \\` + x11', '+a := `x12', '+x13` + x14']),
    [[], ['x1', 'x4'], ['x6', 'x7', 'x9'], ['x11'], [], ['x14']],
  )
})

test('cada lado del diff lleva su estado', () => {
  assert.deepEqual(enlazadas('javascript', ['-/* x1', '+x2()', '-x3', '+x4', '-*/ x5', ' x6']), [[], ['x2'], [], ['x4'], ['x5'], ['x6']])
})

test('un comentario que empezó antes del bloque: con su cierre o con su `*` no se enlaza', () => {
  assert.deepEqual(enlazadas('c', [' x1 explica', '+x2', ' x3 */ x4', ' x5']), [[], [], ['x4'], ['x5']])
  assert.deepEqual(enlazadas('c', ['-x1', ' x2 */', '+x3']), [[], [], ['x3']])
  assert.deepEqual(enlazadas('java', ['  * x1 sin cierre a la vista', ' x2']), [[], ['x2']])
})

test('un bloque nuevo no hereda lo abierto en el anterior', () => {
  assert.deepEqual(enlazadas('go', [' /* x1', '@@ -9 +9 @@', ' x2']), [[], [], ['x2']])
})

test('Python, Rust y shell', () => {
  assert.deepEqual(enlazadas('python', [' """ x1', ' x2 """ + x3  # x4']), [[], ['x3']])
  assert.deepEqual(enlazadas('rust', [" fn f<'a>(xa: &'a X) -> char { '\"' ; xb }", ' r#"x1 " x2"# x3', ' /* /* x4 */ x5 */ x6']), [['xa', 'xb'], ['x3'], ['x6']])
  assert.deepEqual(enlazadas('shell', [' echo ${#x1} $x2 # x3']), [['x1', 'x2']])
})

test('una línea enorme no guarda huecos más allá de lo que se pinta', () => {
  const h = noCodigo('@@ -0,0 +1 @@\n+' + '"a" '.repeat(100000), 'go')
  assert.ok(h[1].length <= 1002, String(h[1].length))
})
