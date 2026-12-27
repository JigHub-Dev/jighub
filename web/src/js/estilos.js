// Quien llega sin app.css en la caché recibe en el HTML solo las reglas que esa página puede usar (internal/web/estilos.go)
// y la hoja entera en un <link media="print" data-resto>, que no frena la pintura. Al llegar se aplica y se anota en una
// cookie: las cargas siguientes la enlazan como siempre. Lo que se traiga después (htmx, islas) espera a que esté.
const resto = document.querySelector('link[data-resto]')
let puesta = !resto // la hoja entera ya se aplica
// Una que falló también tiene .sheet (vacía, o sin permiso de leerla): solo vale la que trae reglas.
const entera = () => {
  try {
    return resto.sheet.cssRules.length > 0
  } catch {
    return false
  }
}

export const estilosListos = new Promise((ok) => {
  if (!resto) return ok()
  const pon = () => {
    resto.media = 'all'
    puesta = true
    document.cookie = 'jighub_css=' + resto.getAttribute('href').split('/').pop() + '; path=/; max-age=31536000; samesite=lax'
    ok()
  }
  if (entera()) return pon()
  if (resto.sheet) return ok() // falló antes de que corriera esto: su aviso ya pasó
  resto.addEventListener('load', pon)
  resto.addEventListener('error', () => ok())
  setTimeout(ok, 10000)
})

let listos = !resto
estilosListos.then(() => (listos = true))
// La hoja falló o tarda más de 10 s: una página traída con htmx saldría a medias, así que se carga entera, que trae dentro
// sus reglas. Un envío que no redirigió se pinta como siempre: volver a pedir su dirección perdería la respuesta.
document.addEventListener('htmx:beforeSwap', (e) => {
  const { boosted, shouldSwap, xhr, requestConfig, pathInfo } = e.detail
  if (puesta || !boosted || !shouldSwap || xhr.status !== 200) return
  if (requestConfig.verb !== 'get' && xhr.responseURL === new URL(pathInfo.finalRequestPath, location.href).href) return
  e.detail.shouldSwap = false
  location.assign(xhr.responseURL)
})
// htmx ya puso su onload: la respuesta se atiende entera, pero cuando la hoja está. Si mientras tanto se canceló, se suelta.
document.addEventListener('htmx:beforeSend', (e) => {
  if (listos) return
  const { xhr } = e.detail
  const sigue = xhr.onload
  xhr.onload = (ev) => estilosListos.then(() => (xhr.readyState === 4 ? sigue.call(xhr, ev) : xhr.onabort()))
})
