import test from 'node:test'
import assert from 'node:assert/strict'
import { plantillasPara } from '../src/islands/plantillas.js'

const junta = (s) => s.toLowerCase().split(/\s+/).filter(Boolean).join(' ')

test('las licencias llevan el año y las frases por las que se reconocen', () => {
  const [mit, isc, bsd2, bsd3] = plantillasPara('docs/LICENSE.md', 2026)
  for (const p of [mit, isc, bsd2, bsd3]) assert.match(p.texto, /Copyright \(c\) 2026/)
  assert.ok(junta(mit.texto).includes('permission is hereby granted, free of charge, to any person obtaining a copy'))
  assert.ok(junta(isc.texto).includes('permission to use, copy, modify, and/or distribute this software for any purpose with or without fee'))
  assert.ok(junta(bsd2.texto).includes('redistribution and use in source and binary forms'))
  assert.ok(!junta(bsd2.texto).includes('neither the name'))
  assert.ok(junta(bsd3.texto).includes('neither the name'))
})

test('.gitignore y .jigignore dejan fuera claves; lo demás no tiene plantillas', () => {
  for (const ruta of ['.gitignore', 'web/.jigignore']) {
    const lista = plantillasPara(ruta)
    assert.ok(lista.length > 3)
    for (const p of lista) {
      assert.match(p.texto, /^# /)
      assert.match(p.texto, /^\.env$/m)
    }
  }
  for (const ruta of ['', 'main.go', 'LICENSES/x', 'license.go', 'gitignore']) assert.deepEqual(plantillasPara(ruta), [], ruta)
})
