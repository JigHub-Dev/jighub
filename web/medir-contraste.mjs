// Mide el contraste de los pares texto/fondo y control/fondo de web/src/css/tokens.css, en claro y oscuro.
// Uso: node web/medir-contraste.mjs   (sale con código 1 si algún par queda bajo su mínimo: 4,5 texto, 3 controles y foco).
import fs from 'node:fs'
import path from 'node:path'
import url from 'node:url'

const css = fs.readFileSync(path.join(path.dirname(url.fileURLToPath(import.meta.url)), 'src/css/tokens.css'), 'utf8')

// --nombre: light-dark(A, B)  |  --nombre: A
const tokens = { claro: {}, oscuro: {} }
for (const m of css.matchAll(/--([a-z0-9-]+):\s*(light-dark\((oklch\([^)]*\)),\s*(oklch\([^)]*\))\)|(oklch\([^)]*\)))\s*[;,]/g)) {
  if (m[3]) { tokens.claro[m[1]] = m[3]; tokens.oscuro[m[1]] = m[4] } else { tokens.claro[m[1]] = tokens.oscuro[m[1]] = m[5] }
}

const parse = (s) => {
  const m = /oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)(?:\s*\/\s*([\d.]+))?\s*\)/.exec(s)
  return { L: +m[1], C: +m[2], h: +m[3], a: m[4] == null ? 1 : +m[4] }
}
const lineal = (c) => {
  const h = (c.h * Math.PI) / 180
  const a = c.C * Math.cos(h), b = c.C * Math.sin(h)
  const l = (c.L + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (c.L - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (c.L - 0.0894841775 * a - 1.291485548 * b) ** 3
  const cl = (x) => Math.min(1, Math.max(0, x))
  return [cl(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s), cl(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s), cl(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s)]
}
const lum = (rgb) => 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2]
// El navegador compone la transparencia sobre valores sRGB codificados (con gamma), no en luz lineal.
const aGamma = (v) => (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055)
const deGamma = (v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
const sobre = (fg, bg) => [0, 1, 2].map((i) => deGamma(aGamma(fg[i]) * fg.a + aGamma(bg[i]) * (1 - fg.a)))
const col = (tema, nombre) => {
  const s = tokens[tema][nombre]
  if (!s) throw new Error('token desconocido: ' + nombre)
  const c = parse(s)
  const rgb = lineal(c)
  rgb.a = c.a
  return rgb
}
const ratio = (a, b) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p)
  return (x + 0.05) / (y + 0.05)
}

const superficies = ['sup-lienzo', 'sup-panel', 'sup-panel-2', 'sup-elevada']
const pares = [] // [fg, bg, mínimo, nota]
for (const s of superficies) for (const t of ['texto', 'texto-2', 'texto-3']) pares.push([t, s, 4.5])
for (const s of ['sup-panel', 'sup-lienzo']) pares.push(['accion-texto', s, 4.5])
pares.push(['accion-sobre', 'accion', 4.5], ['accion-texto', 'accion-suave', 4.5], ['texto', 'accion-suave', 4.5], ['texto-2', 'accion-suave', 4.5])
pares.push(['peligro-solido-sobre', 'peligro-solido', 4.5], ['texto-2', 'neutro-fondo', 4.5])
for (const e of ['ok', 'aviso', 'peligro', 'info']) {
  pares.push([e + '-texto', e + '-fondo', 4.5])
  pares.push([e + '-texto', 'sup-panel', 4.5])
}
pares.push(['accion-texto', 'sup-panel-2', 4.5])
for (const d of ['add', 'del']) {
  pares.push(['texto', `diff-${d}-fondo`, 4.5], [`diff-${d}-texto`, `diff-${d}-gutter`, 4.5], [`diff-${d}-texto`, `diff-${d}-fondo`, 4.5], ['texto-3', `diff-${d}-fondo`, 4.5])
}
pares.push(['texto', 'diff-coincide', 4.5])
// controles, foco e indicadores (3:1)
for (const s of ['sup-panel', 'sup-lienzo', 'sup-panel-2', 'sup-elevada', 'accion-suave', 'neutro-fondo']) pares.push(['foco', s, 3])
// el anillo también cae sobre las filas del diff y la coincidencia de búsqueda (WCAG 1.4.11)
for (const s of ['diff-add-fondo', 'diff-add-gutter', 'diff-del-fondo', 'diff-del-gutter', 'diff-coincide']) pares.push(['foco', s, 3])
pares.push(['borde-control', 'sup-panel', 3], ['accion', 'sup-panel', 3], ['texto-3', 'sup-panel', 3])

let mal = 0
const filas = []
for (const tema of ['claro', 'oscuro']) {
  for (const [f, b, min] of pares) {
    const r = ratio(col(tema, f), col(tema, b))
    if (r < min) mal++
    filas.push({ tema, par: `${f} sobre ${b}`, ratio: +r.toFixed(2), min, ok: r >= min })
  }
  // texto-3 sobre las capas translúcidas de hover y activo, compuestas sobre el panel
  for (const cap of ['sup-hover', 'sup-activa']) {
    const fondo = sobre(col(tema, cap), col(tema, 'sup-panel'))
    for (const t of ['texto-2', 'texto-3']) {
      const r = ratio(col(tema, t), fondo)
      if (r < 4.5) mal++
      filas.push({ tema, par: `${t} sobre ${cap} (sobre panel)`, ratio: +r.toFixed(2), min: 4.5, ok: r >= 4.5 })
    }
  }
  // avatares: 8 matices, iniciales sobre fondo
  for (const h of [235, 350, 80, 190, 130, 25, 55, 165]) {
    const bg = tema === 'claro' ? `oklch(.94 .045 ${h})` : `oklch(.34 .07 ${h})`
    const fg = tema === 'claro' ? `oklch(.36 .1 ${h})` : `oklch(.92 .06 ${h})`
    const l = lineal(parse(bg)), g = lineal(parse(fg))
    const r = ratio(g, l)
    if (r < 4.5) mal++
    filas.push({ tema, par: `avatar matiz ${h}`, ratio: +r.toFixed(2), min: 4.5, ok: r >= 4.5 })
  }
}
const minimo = Math.min(...filas.map((f) => f.ratio))
for (const f of filas.filter((x) => !x.ok || process.argv.includes('--todo'))) console.log(`${f.ok ? 'ok ' : 'MAL'} ${f.tema.padEnd(6)} ${f.par.padEnd(52)} ${f.ratio} (mínimo ${f.min})`)
console.log(`${filas.length} pares medidos, ${mal} bajo su mínimo. Menor razón: ${minimo}`)
process.exit(mal ? 1 : 0)
