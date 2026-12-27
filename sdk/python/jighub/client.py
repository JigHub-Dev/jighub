"""Cliente de jighub sobre ``urllib``: token, reintentos, Idempotency-Key, errores, ETag."""

from __future__ import annotations

import json
import time
import urllib.error
import urllib.request
from email.utils import parsedate_to_datetime
from http.client import HTTPException
from typing import Any, Callable, Dict, Iterator, Mapping, Optional, Tuple
from urllib.parse import urlencode, urlsplit

from . import types_gen as T
from .errors import JighubError, NotModifiedError
from .idempotency import is_creation, new_key
from .outage import DOWN_TEXT, UNKNOWN_TEXT, Outage, explain, is_certificate, like_restart, not_sent, outage
from .page import expand_path, follow
from .services_gen import ChangesService, CodeService, GeneratedClient, IssuesService
from .transport import RequestOptions, ResponseInfo

VERSION = "0.1.0"

_MAX_RESPONSE_BYTES = 64 << 20
_MAX_CACHE_ENTRIES = 256


def _origin(url: str) -> Tuple[str, str, int]:
    parts = urlsplit(url)
    return parts.scheme, parts.hostname or "", parts.port or (443 if parts.scheme == "https" else 80)


class _KeepTokenAtHome(urllib.request.HTTPRedirectHandler):
    """urllib repite todas las cabeceras al seguir una redirección: el token solo sigue dentro del mismo origen."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):  # type: ignore[no-untyped-def]
        new = super().redirect_request(req, fp, code, msg, headers, newurl)
        auth = req.unredirected_hdrs.get("Authorization")
        if new is not None and auth and _origin(newurl) == _origin(req.full_url):
            new.add_unredirected_header("Authorization", auth)
        return new


class CodeServiceWithRaw(CodeService):
    """Servicio de código con lo que no sale de la especificación: los bytes de un archivo y recorrer las búsquedas."""

    def file_raw(
        self, org: str, project: str, path: str, ref: Optional[str] = None,
        trunk: Optional[str] = None, *, options: Optional[RequestOptions] = None,
    ) -> bytes:
        """Los bytes de un archivo tal cual (``?format=raw``, hasta 2 MiB).

        ``ref`` es ``tip`` (lo que hay si no se pone) o un número de cambio (``12`` o ``@12``). Para el archivo con sus
        metadatos usa ``file``. ``trunk`` es el tronco del que se lee (sin él, el principal). Permiso del token: ``project.read``.
        """
        url = expand_path("/api/v1/projects/{org}/{project}/file", {"org": org, "project": project})
        query = {"format": "raw", "path": path, "ref": ref, "trunk": trunk}
        return self._c.request("GET", url, query=query, raw=True, options=options)

    def search_code_pages(self, q: str, *, after: Optional[str] = None, **params: Any) -> Iterator[T.CodeSearch]:
        """``search_code`` en todos los proyectos, siguiendo ``next`` hasta el final."""
        return follow(after, lambda cursor: self.search_code(q, after=cursor, **params))

    def search_uses_pages(
        self, project: str, name: str, *, after: Optional[str] = None, **params: Any
    ) -> Iterator[T.SymbolUses]:
        """``search_uses`` en todos los proyectos, siguiendo ``next`` hasta el final."""
        return follow(after, lambda cursor: self.search_uses(project, name, after=cursor, **params))


class ChangesServiceWithPages(ChangesService):
    """Cambios, con el recorrido de la búsqueda en todos los proyectos."""

    def search_changes_pages(self, q: str, *, after: Optional[str] = None, **params: Any) -> Iterator[T.ChangeSearch]:
        """``search_changes``, siguiendo ``next`` hasta el final."""
        return follow(after, lambda cursor: self.search_changes(q, after=cursor, **params))


class IssuesServiceWithThread(IssuesService):
    """Issues, con el recorrido del hilo."""

    def thread_all(
        self, org: str, project: str, number: str, *, options: Optional[RequestOptions] = None
    ) -> Iterator[T.Comment]:
        """Todos los comentarios del hilo de un issue, pidiendo páginas según se recorren."""

        def fetch(cursor: Optional[str]) -> T.Issue:
            return self.get(org, project, number, limit=100, cursor=cursor, options=options)

        for issue in follow(None, fetch, "thread_next_cursor"):
            yield from issue.get("thread") or []


class Client(GeneratedClient):
    """Cliente de una instalación de jighub. Los servicios (``client.changes``, ``client.issues``…) salen de la especificación.

    ``base_url`` es la raíz de la instalación (``https://hub.example.com``); ``token`` es ``jh_pat_…`` de una persona o
    ``jh_agt_…`` de un agente (sin token el cliente es anónimo y solo lee proyectos públicos). Un 429 se reintenta
    ``max_retries`` veces respetando Retry-After, si no pide esperar más de ``max_retry_wait`` segundos. ``etag_cache``
    guarda en memoria las lecturas con su ETag y las revalida. Las creaciones llevan una Idempotency-Key nueva por llamada
    (o la que pongas en ``RequestOptions.headers``) y se repiten además ante un 409 ``request_in_progress``. Con la
    instalación reiniciándose (502, 503 o conexión cortada) se repite hasta 30 s en total: las lecturas, las creaciones y, de
    lo demás que escribe, solo lo que consta que no llegó o no se hizo. ``max_retries=0`` no repite nunca.
    """

    code: CodeServiceWithRaw
    changes: ChangesServiceWithPages
    issues: IssuesServiceWithThread

    def __init__(
        self,
        base_url: str,
        token: Optional[str] = None,
        *,
        user_agent: Optional[str] = None,
        max_retries: int = 3,
        max_retry_wait: float = 60.0,
        timeout: float = 30.0,
        etag_cache: bool = False,
        opener: Optional[Any] = None,
        sleep: Callable[[float], None] = time.sleep,
    ) -> None:
        super().__init__()
        # urllib también abre file: y ftp:, que no tienen sentido aquí.
        if urlsplit(base_url).scheme not in ("http", "https"):
            raise ValueError("jighub: base_url tiene que empezar por https:// o http://")
        self.code = CodeServiceWithRaw(self)
        self.changes = ChangesServiceWithPages(self)
        self.issues = IssuesServiceWithThread(self)
        self._base = base_url.rstrip("/")
        self._token = (token or "").strip()
        agent = "jighub-python/" + VERSION
        self._user_agent = f"{user_agent.strip()} {agent}" if user_agent else agent
        self._max_retries = max(max_retries, 0)
        self._max_retry_wait = max_retry_wait
        self._timeout = timeout
        self._cache: Optional[Dict[str, Tuple[str, bytes]]] = {} if etag_cache else None
        self._opener = opener or urllib.request.build_opener(_KeepTokenAtHome)
        self._sleep = sleep

    def request(
        self,
        method: str,
        path: str,
        *,
        query: Optional[Mapping[str, Any]] = None,
        body: Any = None,
        raw: bool = False,
        options: Optional[RequestOptions] = None,
    ) -> Any:
        options = options or RequestOptions()
        url = self._base + path + _query_string(query)
        data = None if body is None else json.dumps(body).encode()
        use_cache = self._cache is not None and method == "GET" and not raw and not options.if_none_match
        hit = self._cache.get(url) if use_cache and self._cache is not None else None
        if_none_match = options.if_none_match or (hit[0] if hit else None)

        # Una clave por llamada, la misma en sus reintentos; la de quien llama manda.
        creation = is_creation(method, path)
        extra = options.headers
        if creation and not any(key.lower() == "idempotency-key" for key in extra or {}):
            extra = {**(extra or {}), "Idempotency-Key": new_key()}

        read = method in ("GET", "HEAD")
        down = Outage(creation)
        attempt = 0
        odd = 0  # repeticiones por un nombre o un plazo
        throttled = 0  # 429 y 409 ``request_in_progress``, que van por max_retries
        doubt: Optional[BaseException] = None  # el primer envío que pudo aplicarse sin decirlo

        def final(status: int, error: BaseException) -> BaseException:
            # Tras un envío que pudo aplicarse, ese es el error, salvo que lo último lo aclare (0: no aclara nada).
            if doubt is not None and creation and (status in (0, 401, 429) or status >= 500):
                return doubt
            return error

        while True:
            attempt += 1
            try:
                status, headers, content = self._send(method, url, data, if_none_match, extra)
            except (OSError, HTTPException) as error:
                if self._max_retries == 0 or is_certificate(error):
                    raise
                sent = not not_sent(error)
                repeatable = read or creation
                said: BaseException = error
                if sent and not read:
                    said = explain(UNKNOWN_TEXT, error)
                    doubt = doubt or said
                if sent and not repeatable:
                    raise said
                if not like_restart(error):
                    if not repeatable or odd > 0:
                        raise final(0, said)
                    odd += 1
                wait = down.wait(0.0, self._max_retry_wait)
                if wait is None:
                    raise final(0, said if sent else explain(DOWN_TEXT, error))
                self._sleep(wait)
                continue
            if options.on_response:
                options.on_response(_response_info(status, headers, attempt))

            if status == 429 or (
                creation and status == 409 and _error_from(status, headers, content).code == "request_in_progress"
            ):
                wait = _retry_after(headers, throttled + 1)
                if throttled < self._max_retries and wait is not None and wait <= self._max_retry_wait:
                    throttled += 1
                    self._sleep(wait)
                    continue
                raise final(0 if status == 409 else status, _error_from(status, headers, content, wait))
            if status in (502, 503):
                not_done, stop = outage(content)
                asked = _retry_after(headers, 1) if headers.get("Retry-After") else None
                unsure = not read and not not_done
                failed = _error_from(status, headers, content, asked, UNKNOWN_TEXT if unsure else "" if stop else DOWN_TEXT)
                if unsure:
                    doubt = doubt or failed
                if stop or self._max_retries == 0 or not (read or creation or not_done):
                    raise final(status, failed)
                wait = down.wait(asked or 0.0, self._max_retry_wait)
                if wait is None:
                    raise final(status, failed)
                self._sleep(wait)
                continue
            if status == 304:
                if hit:
                    return _decode(hit[1])
                raise NotModifiedError(headers.get("X-Request-Id") or "")
            if not 200 <= status <= 299:
                raise final(status, _error_from(status, headers, content))
            if raw:
                return content
            result = _decode(content)
            etag = headers.get("ETag")
            if use_cache and etag:
                self._remember(url, etag, content)
            return result

    def _send(
        self,
        method: str,
        url: str,
        data: Optional[bytes],
        if_none_match: Optional[str],
        extra: Optional[Mapping[str, str]],
    ) -> Tuple[int, Any, bytes]:
        req = urllib.request.Request(url, data=data, method=method)
        req.add_header("Accept", "application/json")
        req.add_header("User-Agent", self._user_agent)
        if self._token:
            req.add_unredirected_header("Authorization", "Bearer " + self._token)
        if data is not None:
            req.add_header("Content-Type", "application/json")
        if if_none_match:
            req.add_header("If-None-Match", if_none_match)
        for key, value in (extra or {}).items():
            if key.lower() == "authorization":
                req.add_unredirected_header("Authorization", value)
            else:
                req.add_header(key, value)
        try:
            with self._opener.open(req, timeout=self._timeout) as res:
                return res.status, res.headers, _read(res)
        except urllib.error.HTTPError as error:  # urllib lanza todo lo que no es 2xx, también el 304
            with error:
                return error.code, error.headers, _read(error)

    def _remember(self, url: str, etag: str, content: bytes) -> None:
        if self._cache is None:
            return
        if url not in self._cache and len(self._cache) >= _MAX_CACHE_ENTRIES:
            del self._cache[next(iter(self._cache))]
        self._cache[url] = (etag, content)


def _read(res: Any) -> bytes:
    content = res.read(_MAX_RESPONSE_BYTES + 1)
    if len(content) > _MAX_RESPONSE_BYTES:
        raise ValueError("jighub: la respuesta pasa de 64 MiB")
    return content


def _query_string(query: Optional[Mapping[str, Any]]) -> str:
    """Los parámetros sin valor (None o vacíos) no se mandan."""
    pairs = []
    for key, value in (query or {}).items():
        if value is None or value == "":
            continue
        if isinstance(value, bool):
            value = "true" if value else "false"
        pairs.append((key, value))
    return "?" + urlencode(pairs) if pairs else ""


def _decode(content: bytes) -> Any:
    if not content.strip():
        return None
    try:
        return json.loads(content)
    except ValueError as error:
        raise ValueError("jighub: respuesta que no se entiende") from error


def _number(value: Optional[str]) -> Optional[int]:
    return int(value) if value and value.isdigit() else None


def _response_info(status: int, headers: Any, attempts: int) -> ResponseInfo:
    return ResponseInfo(
        status=status,
        headers=headers,
        etag=headers.get("ETag") or "",
        request_id=headers.get("X-Request-Id") or "",
        attempts=attempts,
        rate_limit=_number(headers.get("X-RateLimit-Limit")),
        rate_remaining=_number(headers.get("X-RateLimit-Remaining")),
        rate_reset=_number(headers.get("X-RateLimit-Reset")),
    )


def _retry_after(headers: Any, attempt: int) -> Optional[float]:
    """Retry-After en segundos (número o fecha). Sin la cabecera, 1, 2, 4…; None si no se entiende."""
    value = (headers.get("Retry-After") or "").strip()
    if not value:
        return float(2 ** min(attempt - 1, 6))
    if value.isdigit():
        return float(value)
    try:
        return max(parsedate_to_datetime(value).timestamp() - time.time(), 0.0)
    except (TypeError, ValueError):
        return None


def _error_from(
    status: int, headers: Any, content: bytes, retry_after: Optional[float] = None, note: str = ""
) -> JighubError:
    """``note`` se añade al mensaje; en una respuesta que no es de la API (la página de un proxy) es el mensaje."""
    text = content.decode("utf-8", "replace").strip()
    error: Dict[str, Any] = {}
    try:
        parsed = json.loads(text)
        if isinstance(parsed, dict) and isinstance(parsed.get("error"), dict):
            error = parsed["error"]
    except ValueError:
        pass  # no era de la API (un proxy, por ejemplo)
    code = error.get("code") or ""
    message = error.get("message") or ("" if code else text[:200])
    if note:
        message = f"{error['message']} {note}" if error.get("message") else note
    request_id = error.get("request_id") or headers.get("X-Request-Id") or ""
    return JighubError(status, code, message, request_id, error.get("details"), retry_after)
