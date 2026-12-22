// Anclas con tilde, eñe o mayúsculas (web/src/js/ancla.js). Los enlaces y los id son los que pinta Go (internal/md/anclas_test.go).
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { anclaDeHash } from '../src/js/ancla.js'

const { ids, casos } = JSON.parse(readFileSync(new URL('../../internal/md/testdata/anclas.json', import.meta.url)))
const pagina = (lista) => ({ getElementById: (id) => (lista.includes(id) ? { id } : null) })

// Lo que alcanza quien pulsa el enlace: el navegador, si el id es el del hash, y si no, anclaDeHash.
const llega = (hash, lista = ids) => (lista.includes(hash.slice(1)) ? hash.slice(1) : (anclaDeHash(hash, pagina(lista))?.id ?? null))

test('los enlaces de la wiki y de un README llegan a su encabezado', () => {
  for (const c of casos) {
    for (const d of ['wiki', 'readme']) assert.equal(llega(c[d]), c.llega, `${d} ${c.enlace}`)
  }
})

test('hash sin codificar, en minúsculas de %XX o con la tilde suelta', () => {
  for (const h of ['#sección', '#secci%c3%b3n', '#seccio%CC%81n']) assert.equal(llega(h), 'u-seccion', h)
})

test('lo que ya llegaba sigue igual', () => {
  // un id exacto (de jighub o sin prefijo) es cosa del navegador, aunque haya también un encabezado parecido
  assert.equal(anclaDeHash('#seccion', pagina(['seccion', 'u-seccion'])), null)
  assert.equal(anclaDeHash('#c-1', pagina(['c-1'])), null)
  // lo escrito tal cual gana a lo plegado (notas al pie: «u-fn:1»)
  assert.equal(llega('#fn:1', ['u-fn:1', 'u-fn-1']), 'u-fn:1')
  // los render sin prefijo
  assert.equal(llega('#Sección', ['seccion']), 'seccion')
})

test('un hash cualquiera no rompe nada', () => {
  for (const h of ['', '#', '#%', '#%F3', '#%E4%B8%AD', '#<img src=x onerror=alert(1)>', '#"]{', '#u-']) assert.equal(llega(h), null, h)
})
