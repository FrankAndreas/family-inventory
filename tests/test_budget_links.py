"""What a booking of the budget became, and the client that reads the budget. Invented people and things only."""

import urllib.error

import pytest
from helpers import add_person, create_thing, login, outside

from app import budget, models


def _link(db, thing_id, **ids):
    thing = db.get(models.Thing, thing_id)
    for key, value in ids.items():
        setattr(thing, f"budget_{key}_id", value)
    db.commit()


def _links(client, headers, query):
    return client.get(f"/api/budget-links?{query}", headers=headers)


@pytest.fixture
def lena(client, admin_headers):
    headers = add_person("Lena")
    return headers, client.get("/api/me", headers=headers).json()["id"]


def test_links_count_visible_and_hidden(client, admin_headers, lena, db):
    _, lena_id = lena
    a = create_thing(client, admin_headers, name="Waschmaschine", visibility="ALL")
    b = create_thing(client, lena[0], name="Tagebuch", owner_id=lena_id, visibility="ONLY_ME")
    _link(db, a["id"], transaction="t1")
    _link(db, b["id"], transaction="t1")
    body = _links(client, admin_headers, "transaction=t1").json()
    assert body == {"visible": [{"id": a["id"], "name": "Waschmaschine"}], "hidden": 1}


def test_asset_and_purchase_booking_are_one(client, admin_headers, db):
    a = create_thing(client, admin_headers, name="Velo")
    _link(db, a["id"], transaction="t1", asset="a1")
    assert [t["id"] for t in _links(client, admin_headers, "asset=a1").json()["visible"]] == [a["id"]]
    both = _links(client, admin_headers, "transaction=t1&asset=a1").json()
    assert both["visible"] == [{"id": a["id"], "name": "Velo"}] and both["hidden"] == 0


def test_binned_things_not_counted(client, admin_headers, db):
    a = create_thing(client, admin_headers, name="Velo")
    _link(db, a["id"], transaction="t1")
    from helpers import CSRF

    assert client.delete(f"/api/things/{a['id']}", headers={**admin_headers, **CSRF}).status_code == 204
    assert _links(client, admin_headers, "transaction=t1").json() == {"visible": [], "hidden": 0}


def test_disposed_things_count(client, admin_headers, db):
    a = create_thing(client, admin_headers, name="Velo", disposed_on="2026-01-01")
    _link(db, a["id"], transaction="t1")
    assert len(_links(client, admin_headers, "transaction=t1").json()["visible"]) == 1


def test_links_refused_outside(client, admin_headers):
    response = _links(client, outside(), "transaction=t1")
    assert response.status_code == 403 and response.json()["detail"] == "not_from_outside"


def test_links_need_a_booking(client, admin_headers):
    assert _links(client, admin_headers, "").status_code == 422


def test_list_filtered_by_booking(client, admin_headers, db):
    a = create_thing(client, admin_headers, name="Velo")
    b = create_thing(client, admin_headers, name="Pumpe")
    create_thing(client, admin_headers, name="Anderes")
    _link(db, a["id"], transaction="t1")
    _link(db, b["id"], asset="a1")
    ids = lambda q: {t["id"] for t in client.get(f"/api/things?{q}", headers=admin_headers).json()}  # noqa: E731
    assert ids("budget_transaction=t1") == {a["id"]}
    assert ids("budget_asset=a1") == {b["id"]}
    assert ids("budget_transaction=t1&budget_asset=a1") == {a["id"], b["id"]}
    assert len(ids("")) == 3


def test_budget_linked_flag(client, admin_headers, db):
    a = create_thing(client, admin_headers, name="Velo")
    other = create_thing(client, admin_headers, name="Pumpe")
    _link(db, a["id"], asset="a1")
    assert client.get(f"/api/things/{a['id']}", headers=admin_headers).json()["budget_linked"] is True
    assert client.get(f"/api/things/{other['id']}", headers=admin_headers).json()["budget_linked"] is False
    assert client.get(f"/api/things/{a['id']}", headers=outside()).json()["budget_linked"] is False


def test_client_maps_errors(family_budget):
    family_budget.transactions["t1"] = {"id": "t1"}
    family_budget.assets["a1"] = {"id": "a1"}
    family_budget.files["f1"] = (b"%PDF", "application/pdf")
    assert budget.client.configured() and budget.client.public_url() == "http://budget.local.test"
    assert budget.client.transaction("tok-Admin", "t1") == {"id": "t1"}
    assert budget.client.asset("tok-Admin", "a1") == {"id": "a1"}
    assert budget.client.attachment("tok-Admin", "f1") == (b"%PDF", "application/pdf")
    assert family_budget.calls[0][0] == "http://budget.test/api/v1/inventory/transactions/t1"
    assert family_budget.calls[0][1]["Authorization"] == "Bearer tok-Admin"
    assert "Cf-Connecting-Ip" not in family_budget.calls[0][1]

    with pytest.raises(budget.BudgetRefused) as refused:
        budget.client.transaction("tok-Admin", "missing")
    assert refused.value.status == 404
    family_budget.allowed_tokens["a1"] = {"tok-Parent"}
    with pytest.raises(budget.BudgetRefused) as refused:
        budget.client.asset("tok-Admin", "a1")
    assert refused.value.status == 403

    def down(url, headers):
        raise urllib.error.URLError("refused")

    budget.client.transport = down
    with pytest.raises(budget.BudgetUnavailable):
        budget.client.transaction("tok-Admin", "t1")
    budget.client.transport = lambda url, headers: (502, b"", "")
    with pytest.raises(budget.BudgetUnavailable):
        budget.client.transaction("tok-Admin", "t1")


def test_client_is_off_without_url(monkeypatch):
    monkeypatch.setenv("BUDGET_URL", "")
    assert not budget.client.configured()


def test_client_is_off_without_public_url(monkeypatch):
    # Both are needed (like the budget side): a link without a base would be a relative "/?booking="
    monkeypatch.setenv("BUDGET_PUBLIC_URL", "")
    assert not budget.client.configured()


def test_budget_link_not_relative_without_public_url(client, admin_headers, family_budget, db, monkeypatch):
    family_budget.transactions["t1"] = {"id": "t1"}
    thing = create_thing(client, admin_headers, name="Velo")
    _link(db, thing["id"], transaction="t1")
    monkeypatch.setenv("BUDGET_PUBLIC_URL", "")
    response = _link_of(client, admin_headers, thing["id"])
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_found"


def test_list_filter_takes_both_ids_as_or(client, admin_headers, db):
    booked = create_thing(client, admin_headers, name="Velo")
    invested = create_thing(client, admin_headers, name="Pumpe")
    other = create_thing(client, admin_headers, name="Anderes")
    _link(db, booked["id"], transaction="t1")
    _link(db, invested["id"], asset="a1")
    _link(db, other["id"], transaction="t2", asset="a2")
    listed = client.get("/api/things?budget_transaction=t1&budget_asset=a1", headers=admin_headers).json()
    assert sorted(t["id"] for t in listed) == sorted([booked["id"], invested["id"]])


def test_list_filter_refused_outside(client, admin_headers):
    for query in ("budget_transaction=t1", "budget_asset=a1"):
        response = client.get(f"/api/things?{query}", headers=outside())
        assert response.status_code == 403 and response.json()["detail"] == "not_from_outside"


def test_list_filter_hides_unseen_things(client, admin_headers, lena, db):
    mine = create_thing(client, admin_headers, name="Velo")
    secret = create_thing(client, lena[0], name="Tagebuch", owner_id=lena[1], visibility="ONLY_ME")
    _link(db, mine["id"], transaction="t1")
    _link(db, secret["id"], transaction="t1")
    listed = client.get("/api/things?budget_transaction=t1", headers=admin_headers).json()
    assert [t["id"] for t in listed] == [mine["id"]]


def test_client_does_not_follow_redirects(monkeypatch):
    """A 3xx is an unavailable budget, and the token is not sent on to the redirect's target."""
    import threading
    from http.server import BaseHTTPRequestHandler, HTTPServer

    seen = []

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            seen.append((self.path, self.headers.get("Authorization")))
            self.send_response(302)
            self.send_header("Location", "/elsewhere")
            self.end_headers()

        def log_message(self, *args):
            pass

    server = HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    monkeypatch.setenv("BUDGET_URL", f"http://127.0.0.1:{server.server_port}")
    try:
        with pytest.raises(budget.BudgetUnavailable):
            budget.BudgetClient().transaction("tok-Admin", "t1")
    finally:
        server.shutdown()
    assert [path for path, _ in seen] == ["/api/v1/inventory/transactions/t1"]


def _link_of(client, headers, thing_id):
    return client.get(f"/api/things/{thing_id}/budget-link", headers=headers)


def test_budget_link_for_parent_at_home(client, admin_headers, family_budget, db):
    family_budget.transactions["t1"] = {"id": "t1"}
    family_budget.assets["a1"] = {"id": "a1"}
    booked = create_thing(client, admin_headers, name="Velo")
    invested = create_thing(client, admin_headers, name="Pumpe")
    _link(db, booked["id"], transaction="t1", asset="a1")
    _link(db, invested["id"], asset="a1")
    assert _link_of(client, admin_headers, booked["id"]).json() == {"url": "http://budget.local.test/?booking=t1"}
    assert _link_of(client, admin_headers, invested["id"]).json() == {"url": "http://budget.local.test/?asset=a1"}
    # The viewer's own token confirmed it
    assert family_budget.calls[0][1]["Authorization"] == "Bearer tok-Admin"


def test_budget_link_falls_back_to_the_asset_when_the_booking_is_refused(client, admin_headers, family_budget, db):
    # The booking is another parent's (403 for this token), the investment is open
    family_budget.transactions["t1"] = {"id": "t1"}
    family_budget.assets["a1"] = {"id": "a1"}
    family_budget.allowed_tokens["t1"] = {"tok-Other"}
    thing = create_thing(client, admin_headers, name="Velo")
    _link(db, thing["id"], transaction="t1", asset="a1")
    assert _link_of(client, admin_headers, thing["id"]).json() == {"url": "http://budget.local.test/?asset=a1"}
    # Both refused: not found, as before
    family_budget.allowed_tokens["a1"] = {"tok-Other"}
    assert _link_of(client, admin_headers, thing["id"]).status_code == 404


def test_budget_link_child_404(client, admin_headers, lena, family_budget, db):
    family_budget.transactions["t1"] = {"id": "t1"}
    thing = create_thing(client, admin_headers, name="Velo")
    _link(db, thing["id"], transaction="t1")
    response = _link_of(client, lena[0], thing["id"])
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_found"
    assert family_budget.calls == []


def test_budget_link_outside_403(client, admin_headers, family_budget, db):
    family_budget.transactions["t1"] = {"id": "t1"}
    thing = create_thing(client, admin_headers, name="Velo")
    _link(db, thing["id"], transaction="t1")
    response = _link_of(client, outside(), thing["id"])
    assert response.status_code == 403 and response.json()["detail"] == "not_from_outside"
    assert family_budget.calls == []


def test_budget_link_when_budget_refuses_404(client, admin_headers, family_budget, db):
    thing = create_thing(client, admin_headers, name="Velo")
    assert _link_of(client, admin_headers, thing["id"]).status_code == 404  # no budget id
    _link(db, thing["id"], transaction="gone")
    response = _link_of(client, admin_headers, thing["id"])
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_found"


def test_budget_link_budget_down_503(client, admin_headers, db, monkeypatch):
    thing = create_thing(client, admin_headers, name="Velo")
    _link(db, thing["id"], transaction="t1")

    def down(url, headers):
        raise budget.BudgetUnavailable("timeout")

    monkeypatch.setattr(budget.client, "transport", down)
    response = _link_of(client, admin_headers, thing["id"])
    assert response.status_code == 503 and response.json()["detail"] == "budget_unavailable"
