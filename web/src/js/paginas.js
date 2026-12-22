// Solo una página de jighub se pinta. Cualquier otra cosa (un archivo crudo, una descarga, una imagen) puede traer marcado y
// atributos hx-* escritos por otra persona, que actuarían con la sesión de quien mira: se abre con una navegación normal. La
// otra capa está en el servidor (internal/web/htmx_paginas.go).
export function soloPaginas(e) {
  const { xhr, shouldSwap, requestConfig, pathInfo } = e.detail
  if (!shouldSwap || xhr.status === 204) return
  const tipo = xhr.getResponseHeader('Content-Type')
  if (tipo ? /^\s*text\/html\s*(;|$)/i.test(tipo) : !xhr.response) return
  e.detail.shouldSwap = false
  const fin = new URL(xhr.responseURL || pathInfo.finalRequestPath, location.href)
  // Una lectura, o una escritura que acabó redirigida, se abre; una escritura fallida no se convierte en otra cosa: se avisa.
  if (xhr.status < 300 && (requestConfig.verb === 'get' || fin.pathname !== new URL(pathInfo.finalRequestPath, location.href).pathname)) {
    location.assign(fin.href)
  } else e.detail.isError = true
}
