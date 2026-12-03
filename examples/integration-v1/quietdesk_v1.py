"""QuietDesk v1 device status and assistance request client."""

from dataclasses import dataclass
import json
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener
from uuid import UUID


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class APIError(Exception):
    def __init__(self, status, code):
        super().__init__(f"QuietDesk HTTP {status} ({code})")
        self.status = status
        self.code = code


def _uuid(value):
    if str(UUID(value)) != value:
        raise ValueError("Expected a canonical lowercase UUID")
    return value


@dataclass(frozen=True)
class Device:
    id: str
    online: bool


@dataclass(frozen=True)
class Receipt:
    id: str
    expires_at: int


@dataclass(frozen=True)
class Assistance:
    id: str
    device_id: str
    reason: str
    state: str
    expires_at: int


class Client:
    version = 1

    def __init__(self, origin, organization, device, token):
        url = urlsplit(origin)
        if (
            not url.hostname
            or url.username is not None
            or url.path not in ("", "/")
            or url.query
            or url.fragment
            or (
                url.scheme != "https"
                and (url.scheme != "http" or url.hostname not in ("127.0.0.1", "::1"))
            )
        ):
            raise ValueError("Supply an HTTPS origin or an HTTP loopback fixture")
        self._url = (
            origin.rstrip("/") + "/api/v1/integrations/organizations/"
            + _uuid(organization) + "/devices/" + _uuid(device)
        )
        self._token = token
        self._opener = build_opener(_NoRedirect(), ProxyHandler({}))

    def device(self):
        response = self._request("GET", "")
        return Device(response["id"], response["online"])

    def create_assistance(self, reason, idempotency_key):
        response = self._request(
            "POST", "/assistance", {"reason": reason},
            {"Idempotency-Key": _uuid(idempotency_key)},
        )
        return Receipt(response["id"], response["expiresAt"])

    def assistance(self, request_id):
        return self._assistance(self._request("GET", "/assistance/" + _uuid(request_id)))

    def revoke_assistance(self, request_id):
        return self._assistance(self._request("DELETE", "/assistance/" + _uuid(request_id)))

    @staticmethod
    def _assistance(response):
        return Assistance(response["id"], response["deviceId"], response["reason"],
                          response["state"], response["expiresAt"])

    def _request(self, method, path, data=None, headers=None):
        headers = {**(headers or {}), "Authorization": "Bearer " + self._token}
        if data is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(data).encode("utf-8")
        request = Request(self._url + path, data=data, headers=headers, method=method)
        try:
            with self._opener.open(request, timeout=5) as response:
                return json.loads(response.read(8192))
        except HTTPError as error:
            with error:
                try:
                    code = json.loads(error.read(8192))["error"]["code"]
                except (ValueError, TypeError, KeyError):
                    code = "http_error"
            raise APIError(error.code, code) from None
