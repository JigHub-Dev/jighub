import test from 'node:test'
import assert from 'node:assert/strict'
import { carpetas, coincide, lee, montaEditorconfig, sangriaDe } from '../src/islands/editorconfig.js'
import { unidadDeCuadro } from '../src/islands/teclas.js'

test('lee raíz, secciones y claves sin mirar mayúsculas', () => {
  const r = lee('# nota\nRoot = TRUE\n\n[*]\nIndent_Style = Space\nindent_size=2\n; otra\n[*.go]\nindent_style = tab\n')
  assert.equal(r.raiz, true)
  assert.deepEqual(r.secciones, [
    { patron: '*', claves: { indent_style: 'space', indent_size: '2' } },
    { patron: '*.go', claves: { indent_style: 'tab' } },
  ])
})

test('los patrones: nombre suelto, ruta, llaves, comodines y clases', () => {
  const si = [
    ['*', 'a/b/c.js'],
    ['*.js', 'a/b/c.js'],
    ['*.{js,ts}', 'x.ts'],
    ['{Makefile,*.mk}', 'sub/Makefile'],
    ['lib/**.js', 'lib/a/b.js'],
    ['/lib/*.js', 'lib/a.js'],
    ['a?.c', 'ab.c'],
    ['[abc].txt', 'b.txt'],
    ['[!abc].txt', 'z.txt'],
  ]
  for (const [patron, ruta] of si) assert.equal(coincide(patron, ruta), true, `${patron} ${ruta}`)
  const no = [
    ['*.js', 'a.jsx'],
    ['lib/*.js', 'lib/a/b.js'],
    ['lib/*.js', 'otra/lib/a.js'],
    ['[!abc].txt', 'a.txt'],
    ['*.{js,ts}', 'x.go'],
    ['', 'a'],
    ['x'.repeat(201), 'x'],
  ]
  for (const [patron, ruta] of no) assert.equal(coincide(patron, ruta), false, `${patron} ${ruta}`)
})

test('un patrón con muchos comodines no cuelga', () => {
  const antes = Date.now()
  assert.equal(coincide('**a'.repeat(60) + 'b', 'a'.repeat(1000)), false)
  assert.equal(coincide('{a,b}'.repeat(30), 'a'), false)
  assert.ok(Date.now() - antes < 1000)
})

test('manda la carpeta más honda y la sección de más abajo', () => {
  const raiz = { dir: '', texto: '[*]\nindent_style=space\nindent_size=4\n[*.yml]\nindent_size=2\n' }
  const dentro = { dir: 'web', texto: '[*.js]\nindent_size=2\n' }
  assert.deepEqual(sangriaDe([raiz], 'a.py'), { estilo: 'space', ancho: 4 })
  assert.deepEqual(sangriaDe([raiz], 'x/a.yml'), { estilo: 'space', ancho: 2 })
  assert.deepEqual(sangriaDe([raiz, dentro], 'web/a.js'), { estilo: 'space', ancho: 2 })
  assert.deepEqual(sangriaDe([{ dir: '', texto: '[*]\nindent_style=tab\ntab_width=8\n' }], 'a.c'), { estilo: 'tab', ancho: 8 })
  assert.deepEqual(sangriaDe([{ dir: '', texto: '[*]\nindent_size=99\n' }], 'a.c'), { estilo: '', ancho: 0 })
})

test('carpetas que se miran, de dentro afuera', () => {
  assert.deepEqual(carpetas('a/b/c.go'), ['a/b', 'a', ''])
  assert.deepEqual(carpetas('c.go'), [''])
  assert.equal(carpetas('1/2/3/4/5/6/7/8/9/c').length, 7)
})

test('la sangría elegida gana al .editorconfig y este al archivo', () => {
  const ta = (dataset, value = 'a\n  b\n') => ({ dataset, value })
  assert.equal(unidadDeCuadro(ta({}), 'a.js'), '  ')
  assert.equal(unidadDeCuadro(ta({ ecEstilo: 'space', ecAncho: '4' }), 'a.js'), '    ')
  assert.equal(unidadDeCuadro(ta({ ecEstilo: 'tab' }), 'a.js'), '\t')
  assert.equal(unidadDeCuadro(ta({ sangria: '8', ecEstilo: 'tab' }), 'a.js'), ' '.repeat(8))
  assert.equal(unidadDeCuadro(ta({ sangria: 'tab' }), 'a.js'), '\t')
  assert.equal(unidadDeCuadro(ta({ ecAncho: '4' }, 'a\n\tb\n'), 'a.js'), '\t') // solo dice el ancho: el tabulador se respeta
  assert.equal(unidadDeCuadro(ta({ ecEstilo: 'space' }, 'a\n\tb\n'), 'a.js'), '    ')
})

test('con la lista del servidor no se pide ningún .editorconfig que no exista', async (t) => {
  const pedidos = []
  const antes = globalThis.fetch
  globalThis.fetch = async (url) => {
    pedidos.push(url)
    return new Response('[*.go]\nindent_style = tab\nindent_size = 4\n')
  }
  t.after(() => {
    globalThis.fetch = antes
  })
  const monta = async (hay) => {
    const ta = { dataset: {}, style: {} }
    await new Promise((listo) => {
      montaEditorconfig(ta, { value: 'a/b/c.go', addEventListener() {} }, '/org/p', listo, new AbortController().signal, hay)
    })
    return ta.style.tabSize
  }
  assert.equal(await monta({}), '')
  assert.deepEqual(pedidos, [])
  assert.equal(await monta({ '': '/org/p/crudo/@3/.editorconfig' }), 4)
  assert.deepEqual(pedidos, ['/org/p/crudo/@3/.editorconfig'])
})
