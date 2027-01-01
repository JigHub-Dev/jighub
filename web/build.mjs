// Empaqueta el front de jighub con esbuild hacia internal/web/static/dist/ (nombres con hash + manifest.json).
// La salida no entra al tronco. No lo corras a mano: `bash scripts/generar.sh` (instala las dependencias y solo rehace si algo cambió).
//
// Escribe en dist/: app-<hash>.css, app-<hash>.js, diff-<hash>.js, diff-<hash>.css, iconos-<hash>.svg, fuentes woff2 con hash,
// licencias/, manifest.json (nombre lógico -> archivo), tamanos.json (KB medidos) y una copia .gz y .br de cada texto.
// También copia Temml (TeX a MathML, lo ejecuta el servidor) a internal/md/temml/.
import * as esbuild from 'esbuild'
import { gzip } from 'pako'
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import url from 'node:url'
import zlib from 'node:zlib'

const raiz = path.resolve(path.dirname(url.fileURLToPath(import.meta.url)), '..')
const src = (p) => path.join(raiz, 'web/src', p)
const dist = path.join(raiz, 'internal/web/static/dist')
// Presupuesto por tipo de página, en KB gzip (docs/design/07-web.md). Pasarlo avisa; lo que hace fallar el build es pasarlo
// en la mitad otra vez (TOPE), que es lo que da una librería metida por error. Lo que se descarga al usarlo no tiene tope,
// pero se mide.
const PRESUPUESTO = { normal: { js: 50, css: 60 }, trabajo: { js: 150, css: 60 } }
const TOPE = 1.5
// Cada clase de página con las islas que puede llegar a cargar sola. Una isla que no salga aquí ni en ALUSARLA se mide como
// una página normal propia: entra en el presupuesto aunque nadie la haya clasificado.
const PAGINAS = {
  normal: {
    base: [], codigo: ['codigo', 'arbol', 'archivo', 'simbolos', 'diagrama', 'zoom'], issues: ['issues', 'adjuntar', 'diagrama', 'citar'], conversacion: ['vivo-sse', 'diagrama', 'citar'],
    mapa: ['codigo', 'arbol', 'archivo', 'mapa'], bandeja: ['mirar', 'vivo-sse'], busqueda: ['busqueda'], acceso: ['passkeys'], subir: ['subir'], varios: ['varios'], foto: ['recorte'], telefono: ['telefono'],
  },
  trabajo: { diff: ['diff', 'diagrama'], editor: ['edicion', 'diff', 'diagrama'], tablero: ['tablero', 'issues', 'diagrama'] },
}
// La paleta al abrirla, las respuestas guardadas al acercarse a un cuadro, las sugerencias de @ y # al entrar en uno, Mermaid
// cuando hay un diagrama a la vista, el guion de las citas de código cuando un texto lleva un enlace a líneas y el reatado de
// avisos en el navegador donde se activaron.
const ALUSARLA = ['precarga', 'paleta', 'respuestas', 'autocompletar', 'escribir', 'lineas', 'porque', 'tramos', 'cabecera-fija', 'reata', 'marco-mermaid', 'marco-diagrama']

fs.rmSync(dist, { recursive: true, force: true })
fs.mkdirSync(dist, { recursive: true })

const manifest = {}
const rel = (p) => path.relative(raiz, p)
const comunes = { bundle: true, minify: true, legalComments: 'none', target: 'es2022', outdir: dist, metafile: true, absWorkingDir: raiz, logLevel: 'warning', charset: 'utf8' }
// En cada página y en cada cambio, htmx recorre todos los elementos y sus atributos buscando «hx-on:», que aquí no hace nada
// (allowEval = false, js/htmx.js). Con miles de filas se nota: la búsqueda se cambia por una que no mira nada. Si otra versión
// de htmx la escribe distinto, el build falla.
const BUSCA_HX_ON = /createExpression\('\.\/\/\*\[@\*\[ starts-with\(name\(\), "hx-on:"\)(?:'\+'|[^'])*'\)/
const sinBuscarHxOn = (htmx) => {
  if (!BUSCA_HX_ON.test(htmx)) throw new Error('htmx cambió su búsqueda de hx-on: revisar web/build.mjs')
  return htmx.replace(BUSCA_HX_ON, "createExpression('self::node()[false()]')")
}
// La mínima oficial de htmx pesa 1,6 KB (gzip) menos que minificar su ESM aquí; solo le falta el export. Vale también para
// el «import htmx» de idiomorph: así entra una sola copia.
const htmxMinima = {
  name: 'htmx-minima',
  setup: (b) => {
    b.onResolve({ filter: /^htmx\.org$/ }, () => ({ path: path.join(raiz, 'node_modules/htmx.org/dist/htmx.min.js') }))
    b.onLoad({ filter: /htmx\.min\.js$/ }, (a) => ({ contents: sinBuscarHxOn(fs.readFileSync(a.path, 'utf8')) + ';export default htmx', loader: 'js' }))
  },
}

// Lleva las salidas de esbuild al manifest: clave = nombre lógico declarado en entryPoints (más la extensión de la salida).
function registra(meta, entradas) {
  const porEntrada = new Map(Object.entries(entradas).map(([nombre, ruta]) => [rel(ruta), nombre]))
  for (const [salida, info] of Object.entries(meta.outputs)) {
    const archivo = path.basename(salida)
    if (info.entryPoint && porEntrada.has(info.entryPoint)) {
      manifest[porEntrada.get(info.entryPoint) + path.extname(salida)] = archivo
    } else if (/\.(woff2|webp)$/.test(salida)) {
      const origen = Object.keys(info.inputs).find((i) => i.endsWith(path.extname(salida)))
      manifest[(salida.endsWith('.webp') ? 'landing/' : 'fonts/') + path.basename(origen)] = archivo
    }
  }
}

// CSS (las fuentes se copian con hash y la URL del CSS se reescribe a /static/<archivo>)
{
  const entradas = { app: src('css/app.css'), diff: src('css/diff.css'), paleta: src('css/paleta.css'), landing: src('css/landing.css'), autocompletar: src('css/autocompletar.css'), tablero: src('css/isla-tablero.css'), subir: src('css/isla-subir.css'), recorte: src('css/isla-recorte.css') }
  const r = await esbuild.build({
    ...comunes, entryPoints: entradas, entryNames: '[name]-[hash]', assetNames: '[name]-[hash]', publicPath: '/static',
    loader: { '.woff2': 'file', '.webp': 'file' },
  })
  registra(r.metafile, entradas)
}

// JS: el shell es un IIFE clásico; la isla es un módulo que app.js importa bajo demanda.
{
  const entradas = { app: src('js/app.js'), landing: src('js/landing.js'), telefono: src('js/telefono.js') }
  const r = await esbuild.build({ ...comunes, entryPoints: entradas, entryNames: '[name]-[hash]', format: 'iife', plugins: [htmxMinima] })
  registra(r.metafile, entradas)
}
// Las islas comparten preact en un trozo común (chunk-<hash>.js) en vez de llevar cada una su copia: ahorra ~4 KB gzip cuando
// se abren dos islas en la misma página (diff + paleta). islaChunks: nombre lógico de la isla -> trozos que importa.
const islaChunks = {}
{
  const entradas = { diff: src('islands/diff.jsx'), paleta: src('islands/paleta.jsx'), tablero: src('islands/tablero.jsx'), simbolos: src('islands/simbolos.js'), 'vivo-sse': src('islands/vivo-sse.js') }
  const r = await esbuild.build({
    ...comunes, entryPoints: entradas, entryNames: '[name]-[hash]', chunkNames: 'chunk-[hash]', splitting: true, format: 'esm', jsx: 'automatic', jsxImportSource: 'preact',
  })
  registra(r.metafile, entradas)
  const porEntrada = new Map(Object.entries(entradas).map(([nombre, ruta]) => [rel(ruta), nombre]))
  for (const info of Object.values(r.metafile.outputs)) {
    if (info.entryPoint && porEntrada.has(info.entryPoint)) {
      islaChunks[porEntrada.get(info.entryPoint)] = info.imports.filter((i) => i.kind === 'import-statement').map((i) => path.basename(i.path))
    }
  }
}

// Islas «archivo» (copiar ruta y ajustar líneas de la vista de un archivo), «arbol» (árbol lateral de carpeta y archivo) y
// «diagrama» (el gestor de los marcos de Mermaid): sin Preact, así que van aparte del trozo común. Con ellas van «passkeys» e
// «issues» y los demás guiones de js/ que shell.js carga solo en sus páginas.
{
  const entradas = { archivo: src('islands/archivo.js'), edicion: src('islands/edicion.js'), varios: src('islands/varios.js'), arbol: src('islands/arbol.js'), diagrama: src('islands/diagrama.js'), documentos: src('js/documentos.js'), passkeys: src('js/passkeys.js'), issues: src('js/issues.js'), codigo: src('js/codigo.js'), mirar: src('js/mirar.js'), busqueda: src('js/busqueda.js'), respuestas: src('js/respuestas.js'), autocompletar: src('js/autocompletar.js'), subir: src('islands/subir.js'), recorte: src('js/recorte.js'), adjuntar: src('js/adjuntar.js'), precarga: src('js/precarga.js'), lineas: src('js/lineas.js'), porque: src('js/porque.js'), tramos: src('js/tramos.js'), 'cabecera-fija': src('js/cabecera-fija.js'), citar: src('js/citar.js'), reata: src('js/reata.js'), escribir: src('js/escribir.js'), mapa: src('islands/mapa.js'), zoom: src('js/zoom.js') }
  const r = await esbuild.build({ ...comunes, entryPoints: entradas, entryNames: '[name]-[hash]', format: 'esm' })
  registra(r.metafile, entradas)
}

// El marco aislado de los diagramas (internal/web/marco.go): Mermaid y lo que lo maneja, como scripts clásicos (un módulo
// pediría CORS desde un origen opaco). Van aparte de las páginas y no cuentan en su presupuesto: solo se descargan cuando hay
// un diagrama a la vista. Van en dos archivos para que cambiar el nuestro no vuelva a meter Mermaid en el historial.
{
  const entradas = { 'marco-mermaid': src('marco/mermaid.js'), 'marco-diagrama': src('marco/diagrama.js') }
  const r = await esbuild.build({ ...comunes, entryPoints: entradas, entryNames: '[name]-[hash]', format: 'iife', legalComments: 'eof' })
  registra(r.metafile, { 'marco-mermaid': entradas['marco-mermaid'], 'marco-diagrama': entradas['marco-diagrama'] })
}

// Temml: copia fija de la versión de package.json para el servidor (internal/md/tex.go).
fs.mkdirSync(path.join(raiz, 'internal/md/temml'), { recursive: true })
for (const [de, a] of [['dist/temml.min.js', 'temml.min.js'], ['LICENSE', 'LICENSE']]) {
  fs.copyFileSync(path.join(raiz, 'node_modules/temml', de), path.join(raiz, 'internal/md/temml', a))
}

// Las imágenes de la portada que solo pide el HTML (las que pide el CSS ya entraron arriba).
for (const f of fs.readdirSync(src('landing'))) {
  if (manifest['landing/' + f]) continue
  const b = fs.readFileSync(src('landing/' + f))
  const nombre = `${f.slice(0, -'.webp'.length)}-${crypto.createHash('sha256').update(b).digest('hex').slice(0, 8)}.webp`
  fs.writeFileSync(path.join(dist, nombre), b)
  manifest['landing/' + f] = nombre
}

// Sprite de iconos y licencias
{
  const b = fs.readFileSync(src('iconos.svg'))
  const h = crypto.createHash('sha256').update(b).digest('hex').slice(0, 8)
  fs.writeFileSync(path.join(dist, `iconos-${h}.svg`), b)
  manifest['iconos.svg'] = `iconos-${h}.svg`
  fs.mkdirSync(path.join(dist, 'licencias'))
  for (const f of fs.readdirSync(src('licencias'))) fs.copyFileSync(src('licencias/' + f), path.join(dist, 'licencias', f))
}

// Medición y precompresión
const k = (n) => +(n / 1024).toFixed(2)
const tam = {}
const comprime = (nombre) => {
  const b = fs.readFileSync(path.join(dist, nombre))
  // gzip en JavaScript, con la versión fijada en package-lock.json: el zlib de Node cambia según cómo se instaló y la misma
  // página daba otra medida en otra máquina. La cabecera va sin fecha y el archivo sale siempre igual.
  const gz = gzip(b, { level: 9 })
  const br = zlib.brotliCompressSync(b, { params: { [zlib.constants.BROTLI_PARAM_QUALITY]: 11, [zlib.constants.BROTLI_PARAM_SIZE_HINT]: b.length } })
  fs.writeFileSync(path.join(dist, nombre + '.gz'), gz)
  fs.writeFileSync(path.join(dist, nombre + '.br'), br)
  return { crudo_kb: k(b.length), gzip_kb: k(gz.length), brotli_kb: k(br.length) }
}
for (const logico of Object.keys(manifest).filter((n) => /\.(js|css|svg)$/.test(n))) tam[logico] = comprime(manifest[logico])
const tamChunk = {}
for (const f of new Set(Object.values(islaChunks).flat())) tamChunk[f] = comprime(f)
const suma = (kb) => +kb.reduce((s, v) => s + v, 0).toFixed(2)
// JS de una página = app.js + cada isla + los trozos comunes de esas islas, contados una vez. CSS: el común y el de cada isla.
const mide = (islas) => ({
  js_gzip_kb: suma([tam['app.js'].gzip_kb, ...islas.map((i) => tam[i + '.js'].gzip_kb), ...[...new Set(islas.flatMap((i) => islaChunks[i] || []))].map((f) => tamChunk[f].gzip_kb)]),
  css_gzip_kb: suma([tam['app.css'].gzip_kb, ...islas.map((i) => tam[i + '.css']?.gzip_kb ?? 0)]),
})

const clasificadas = new Set(['app', ...ALUSARLA, ...Object.values(PAGINAS).flatMap((g) => Object.values(g).flat())])
for (const n of Object.keys(manifest).filter((n) => n.endsWith('.js')).map((n) => n.slice(0, -3))) {
  if (!clasificadas.has(n)) PAGINAS.normal[n + ' (sin clasificar)'] = [n]
}
const paginas = {}
const avisos = []
const excesos = []
for (const [tipo, grupo] of Object.entries(PAGINAS)) {
  for (const [nombre, islas] of Object.entries(grupo)) {
    const p = (paginas[nombre] = { tipo, islas, ...mide(islas.filter((i) => tam[i + '.js'])) })
    for (const de of ['js', 'css']) {
      const kb = p[de + '_gzip_kb']
      const objetivo = PRESUPUESTO[tipo][de]
      if (kb <= objetivo) continue
      const archivos = ['app', ...islas].filter((i) => tam[i + '.' + de]).map((i) => [i + '.' + de, tam[i + '.' + de].gzip_kb])
      if (de === 'js') archivos.push(...[...new Set(islas.flatMap((i) => islaChunks[i] || []))].map((f) => [f, tamChunk[f].gzip_kb]))
      const [mayor, peso] = archivos.sort((a, b) => b[1] - a[1])[0]
      const linea = `${nombre}: ${de.toUpperCase()} ${kb} KB gzip, ${suma([kb, -objetivo])} KB por encima de ${objetivo}; lo que más pesa es ${mayor} (${peso} KB)`
      if (kb > objetivo * TOPE) excesos.push(`${linea}. El build falla a partir de ${objetivo * TOPE} KB`)
      else avisos.push(linea)
    }
  }
}
const al_usarlo = Object.fromEntries(ALUSARLA.filter((n) => tam[n + '.js']).map((n) => [n, tam[n + '.js'].gzip_kb]))

fs.writeFileSync(path.join(dist, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
fs.writeFileSync(path.join(dist, 'tamanos.json'), JSON.stringify({ presupuesto_gzip_kb: PRESUPUESTO, paginas, al_usarlo, entradas: tam }, null, 2) + '\n')

console.log('Archivos:', Object.entries(manifest).map(([l, a]) => `${l} -> ${a}`).join('\n         '))
for (const [n, v] of Object.entries(tam)) console.log(`${n.padEnd(11)} ${String(v.crudo_kb).padStart(7)} KB  gzip ${String(v.gzip_kb).padStart(6)} KB  br ${String(v.brotli_kb).padStart(6)} KB`)
for (const [n, v] of Object.entries(paginas)) console.log(`Página ${n.padEnd(14)} ${v.tipo.padEnd(7)} JS ${String(v.js_gzip_kb).padStart(6)}/${PRESUPUESTO[v.tipo].js} KB  CSS ${String(v.css_gzip_kb).padStart(6)}/${PRESUPUESTO[v.tipo].css} KB`)
for (const [n, v] of Object.entries(al_usarlo)) console.log(`Al usarlo ${n.padEnd(14)} JS ${v} KB (sin tope)`)
if (avisos.length) console.warn('Aviso de peso del front (no para el build):\n  ' + avisos.join('\n  '))
if (excesos.length) {
  console.error('Se pasó del presupuesto del front:\n  ' + excesos.join('\n  '))
  process.exit(1)
}
