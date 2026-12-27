// Sin la hoja entera, navegar con htmx carga la página entera: trae dentro sus propias reglas. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'

const origen = 'https://jighub.test'
let abierto
const oyentes = {}
const enHoja = {}
const resto = { media: 'print', sheet: null, addEventListener: (n, f) => (enHoja[n] = f), getAttribute: () => '/static/app-X.css' }
globalThis.location = { href: origen + '/equipo/p/', assign: (u) => (abierto = u) }
globalThis.document = { cookie: '', querySelector: () => resto, addEventListener: (n, f) => (oyentes[n] = f) }
globalThis.setTimeout = () => 0 // el plazo de 10 s no se cumple solo
const { estilosListos } = await import('../src/js/estilos.js')

function llega({ boosted = true, estado = 200, verbo = 'get', ruta = '/equipo/p/issues', fin = origen + ruta } = {}) {
  abierto = undefined
  const detail = { boosted, shouldSwap: true, xhr: { status: estado, responseURL: fin }, requestConfig: { verb: verbo }, pathInfo: { finalRequestPath: ruta } }
  oyentes['htmx:beforeSwap']({ detail })
  return detail
}

test('si la hoja no llegó, navegar es una carga entera', async () => {
  enHoja.error()
  await estilosListos
  for (const caso of [{}, { verbo: 'post', fin: origen + '/equipo/p/issues/7' }]) {
    assert.equal(llega(caso).shouldSwap, false, JSON.stringify(caso))
    assert.equal(abierto, caso.fin ?? origen + '/equipo/p/issues')
  }
})

test('un fragmento, un error o un envío sin redirección se pintan como siempre', () => {
  for (const caso of [{ boosted: false }, { estado: 422 }, { verbo: 'post' }]) {
    assert.equal(llega(caso).shouldSwap, true, JSON.stringify(caso))
    assert.equal(abierto, undefined)
  }
})

test('con la hoja puesta, htmx pinta', () => {
  resto.sheet = { cssRules: [1] }
  enHoja.load()
  assert.equal(resto.media, 'all')
  assert.equal(llega().shouldSwap, true)
  assert.equal(abierto, undefined)
})

// Si la descarga falla antes de que corra app.js no llega ningún aviso, y aun así .sheet ya no es null.
test('una hoja que falló antes de correr el guion no se da por puesta', async () => {
  const sinPermiso = {
    get cssRules() {
      throw new Error('SecurityError')
    },
  }
  for (const [n, sheet] of [sinPermiso, { cssRules: [] }].entries()) {
    Object.assign(resto, { media: 'print', sheet })
    document.cookie = ''
    await (await import('../src/js/estilos.js?fallida' + n)).estilosListos
    assert.equal(resto.media, 'print')
    assert.equal(document.cookie, '')
    assert.equal(llega().shouldSwap, false)
  }
})
