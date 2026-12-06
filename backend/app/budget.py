"""The family budget (FrankAndreas/family-budget-dashboard) as the inventory reads it: a booking, an investment and a
receipt file, with the viewer's own hub token, so the budget decides what that person may see. Home only: the budget
refuses anything that carries Cf-Connecting-Ip, so callers never ask for a request from outside."""

import json
import urllib.error
import urllib.parse
import urllib.request
from collections.abc import Callable

from . import config

TIMEOUT_SECONDS = 5

# url, headers -> status, body, content type
Transport = Callable[[str, dict[str, str]], tuple[int, bytes, str]]


class BudgetUnavailable(Exception):
    """The budget doesn't answer (down, timeout, 5xx): the person can try again later."""


class BudgetRefused(Exception):
    """The budget answered with a 4xx: 404 (not there, or not for this person), 403 (a child), 401 (our login was not
    accepted); `.status` tells which."""

    def __init__(self, status: int):
        super().__init__(status)
        self.status = status


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """A redirect comes back as its status: following it would carry the person's token to wherever it points."""

    def redirect_request(self, *args, **kwargs):
        return None


_opener = urllib.request.build_opener(_NoRedirect)


def _http(url: str, headers: dict[str, str]) -> tuple[int, bytes, str]:
    request = urllib.request.Request(url, headers=headers)
    try:
        with _opener.open(request, timeout=TIMEOUT_SECONDS) as response:  # nosec B310 - the budget's URL
            return response.status, response.read(), response.headers.get("Content-Type", "")
    except urllib.error.HTTPError as error:
        return error.code, b"", ""
    except (urllib.error.URLError, OSError) as error:
        # Only the kind of failure: the request carries the person's login
        raise BudgetUnavailable(type(error).__name__) from None


def _segment(value: str) -> str:
    """An id from the page as one segment of the budget's path: it can't reach another of the budget's endpoints."""
    if value in ("", ".", ".."):
        raise BudgetRefused(404)
    return urllib.parse.quote(value, safe="")


class BudgetClient:
    """Settings are read when used: BUDGET_URL (how the backend reaches the budget) and BUDGET_PUBLIC_URL (the
    browser's address of it). Empty: the connection is off."""

    def __init__(self, transport: Transport | None = None):
        self.transport: Transport = transport or _http

    def configured(self) -> bool:
        return bool(config.env("BUDGET_URL") and config.env("BUDGET_PUBLIC_URL"))

    def public_url(self) -> str:
        return config.env("BUDGET_PUBLIC_URL").rstrip("/")

    def _get(self, token: str, path: str) -> tuple[bytes, str]:
        url = f"{config.env('BUDGET_URL').rstrip('/')}/api/v1/{path}"
        try:
            status, body, content_type = self.transport(url, {"Authorization": f"Bearer {token}"})
        except BudgetUnavailable:
            raise
        except (urllib.error.URLError, OSError) as error:
            raise BudgetUnavailable(type(error).__name__) from None
        # 3xx: a misconfigured address, not an answer of the budget
        if status >= 500 or 300 <= status < 400:
            raise BudgetUnavailable(str(status))
        if status != 200:
            raise BudgetRefused(status)
        return body, content_type

    def _json(self, token: str, path: str) -> dict:
        body, _ = self._get(token, path)
        try:
            return json.loads(body)
        except ValueError:
            raise BudgetUnavailable("ValueError") from None

    def transaction(self, token: str, transaction_id: str) -> dict:
        return self._json(token, f"inventory/transactions/{_segment(transaction_id)}")

    def asset(self, token: str, asset_id: str) -> dict:
        return self._json(token, f"inventory/assets/{_segment(asset_id)}")

    def attachment(self, token: str, attachment_id: str) -> tuple[bytes, str]:
        """The file's bytes and content type."""
        return self._get(token, f"attachments/{_segment(attachment_id)}")


client = BudgetClient()
