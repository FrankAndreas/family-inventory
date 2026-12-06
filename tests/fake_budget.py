"""A stand-in for the family budget in the backend tests: a transport for budget.client, answering as the budget's
inventory endpoints do. Invented bookings only: the repository is public."""

import json


class FakeBudget:
    """Callable as a transport (url, headers -> status, body, content type). `allowed_tokens`: for an id listed there
    only those tokens may read it (403 otherwise); others are open to every token."""

    def __init__(self, base: str = "http://budget.test"):
        self.base = base
        self.transactions: dict[str, dict] = {}
        self.assets: dict[str, dict] = {}
        self.files: dict[str, tuple[bytes, str]] = {}
        self.allowed_tokens: dict[str, set[str]] = {}
        self.calls: list[tuple[str, dict[str, str]]] = []

    def __call__(self, url: str, headers: dict[str, str]) -> tuple[int, bytes, str]:
        self.calls.append((url, headers))
        # The budget's auth refuses anything that came through the tunnel
        if "Cf-Connecting-Ip" in headers:
            return 401, b"", ""
        scheme, _, token = headers.get("Authorization", "").partition(" ")
        if scheme != "Bearer" or not token:
            return 401, b"", ""
        path = url.removeprefix(f"{self.base}/api/v1/")
        kind, _, key = path.rpartition("/")
        if key in self.allowed_tokens and token not in self.allowed_tokens[key]:
            return 403, b"", ""
        if kind == "inventory/transactions" and key in self.transactions:
            return 200, json.dumps(self.transactions[key]).encode(), "application/json"
        if kind == "inventory/assets" and key in self.assets:
            return 200, json.dumps(self.assets[key]).encode(), "application/json"
        if kind == "attachments" and key in self.files:
            body, content_type = self.files[key]
            return 200, body, content_type
        return 404, b"", ""
