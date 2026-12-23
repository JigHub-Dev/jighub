"""Lo que comparten el cliente (client.py) y los servicios generados (services_gen.py)."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Callable, Mapping, Optional


@dataclass
class ResponseInfo:
    """Datos de la respuesta HTTP que no están en el resultado."""

    status: int
    headers: Mapping[str, str]
    etag: str
    request_id: str
    attempts: int  # peticiones hechas: más de una si hubo reintentos por 429
    # X-RateLimit-*: tope por minuto, lo que queda y cuándo se renueva (segundos desde 1970); None si no vienen
    rate_limit: Optional[int] = None
    rate_remaining: Optional[int] = None
    rate_reset: Optional[int] = None


@dataclass
class RequestOptions:
    """Ajustes de una sola llamada."""

    # ETag que ya tienes: si el contenido no cambió, la llamada lanza NotModifiedError
    if_none_match: Optional[str] = None
    headers: Optional[Mapping[str, str]] = None
    # recibe el estado, el ETag y los límites de uso de cada respuesta
    on_response: Optional[Callable[[ResponseInfo], None]] = None


class Transport:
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
        raise NotImplementedError


class Service:
    def __init__(self, client: Transport) -> None:
        self._c = client
