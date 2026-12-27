"""Errores de la API."""

from __future__ import annotations

from typing import Any, Optional


class JighubError(Exception):
    """Una respuesta de error de la API: ``{"error": {"code", "message", "request_id"}}`` más el estado HTTP.

    ``code`` es el código estable de la API (``not_found``, ``rate_limited``…), vacío si la respuesta no era de la API;
    ``retry_after`` son los segundos que pidió esperar el servidor en un 429, un 502 o un 503.
    """

    def __init__(
        self,
        status: int,
        code: str = "",
        message: str = "",
        request_id: str = "",
        details: Any = None,
        retry_after: Optional[float] = None,
    ) -> None:
        text = f"jighub: {status}"
        if code:
            text += f" {code}"
        if message:
            text += f": {message}"
        if request_id:
            text += f" (request_id {request_id})"
        super().__init__(text)
        self.status = status
        self.code = code
        self.message = message
        self.request_id = request_id
        self.details = details
        self.retry_after = retry_after


class NotModifiedError(JighubError):
    """Lo lanzan las lecturas con ``if_none_match`` cuando el servidor contesta 304: lo guardado sigue valiendo."""

    def __init__(self, request_id: str = "") -> None:
        super().__init__(304, message="sin cambios", request_id=request_id)
