"""New things from a booking or an investment of the budget, with its receipts copied. Invented bookings, people and
receipts only: the repository is public."""

import pytest
from helpers import CSRF, PDF, add_person, image_bytes, outside, remove_from_hub

from app import budget, models

RECEIPT_PDF = {"id": "f1", "filename": "quittung-velo.pdf", "content_type": "application/pdf"}
RECEIPT_MAIL = {"id": "f2", "filename": "bestellung.eml", "content_type": "message/rfc822"}


def _hub_id(db, name):
    return db.query(models.User).filter(models.User.name == name).one().hub_id


@pytest.fixture
def lena(client, admin_headers, db):
    headers = add_person("Lena")
    lena_id = client.get("/api/me", headers=headers).json()["id"]
    return headers, lena_id, _hub_id(db, "Lena")


@pytest.fixture
def booking(family_budget, lena):
    """A purchase of a bike with a discount line, its receipt as a PDF and the order's e-mail."""
    family_budget.transactions["t1"] = {
        "id": "t1",
        "date": "2026-09-14",
        "text": "Velohaus Muster",
        "amount_cents": 84900,
        "account_owner_hub_id": 1,
        "member_hub_id": lena[2],
        "asset_id": None,
        "items": [
            {"id": "i1", "name": "Velo", "amount_cents": 89900, "person_hub_id": lena[2]},
            {"id": "i2", "name": "Rabatt", "amount_cents": -5000, "person_hub_id": None},
        ],
        "attachments": [RECEIPT_PDF, RECEIPT_MAIL],
    }
    family_budget.files["f1"] = (PDF, "application/pdf")
    family_budget.files["f2"] = (b"From: shop@example.test\n\nDanke", "message/rfc822")
    return family_budget.transactions["t1"]


def _preview(client, headers, source, key):
    return client.get(f"/api/budget/{source}/{key}", headers=headers)


def _import(client, headers, things, source="transaction", key="t1"):
    return client.post(
        "/api/budget/things", json={"source": source, "id": key, "things": things}, headers={**headers, **CSRF}
    )


def _things(db):
    db.expire_all()
    return db.query(models.Thing).all()


def _stored_files(tmp_path):
    return [p for folder in ("files", "thumbs") if (tmp_path / folder).exists() for p in (tmp_path / folder).iterdir()]


def test_preview_booking(client, admin_headers, lena, booking):
    response = _preview(client, admin_headers, "transactions", "t1")
    assert response.status_code == 200, response.text
    body = response.json()
    assert body["source"] == "transaction" and body["id"] == "t1" and body["transaction_id"] == "t1"
    assert body["date"] == "2026-09-14" and body["text"] == "Velohaus Muster" and body["amount_cents"] == 84900
    assert body["suggested_owner_id"] == lena[1]
    assert body["items"][0]["suggested_owner_id"] == lena[1]
    assert body["items"][0]["pickable"] is True
    assert body["items"][1]["pickable"] is False
    assert body["items"][1]["suggested_owner_id"] is None
    assert [r["copied"] for r in body["receipts"]] == [True, False]
    assert body["receipts"][0]["filename"] == "quittung-velo.pdf"
    assert body["links"] == {"visible": [], "hidden": 0}


def test_preview_unknown_person_no_suggestion(client, admin_headers, lena, booking):
    booking["items"][0]["person_hub_id"] = 999
    booking["member_hub_id"] = None
    body = _preview(client, admin_headers, "transactions", "t1").json()
    assert body["items"][0]["suggested_owner_id"] is None and body["suggested_owner_id"] is None

    booking["items"][0]["person_hub_id"] = lena[2]
    booking["member_hub_id"] = lena[2]
    remove_from_hub("Lena")
    # The people are refreshed with the Admin's next request
    client.get("/api/me", headers=admin_headers)
    body = _preview(client, admin_headers, "transactions", "t1").json()
    assert body["items"][0]["suggested_owner_id"] is None and body["suggested_owner_id"] is None


def test_preview_asset_reads_purchase_booking(client, admin_headers, lena, booking, family_budget):
    booking["asset_id"] = "a1"
    family_budget.assets["a1"] = {
        "id": "a1",
        "name": "Velo Lena",
        "price_cents": 89900,
        "purchase_date": "2026-09-14",
        "owner_hub_id": lena[2],
        "common": False,
        "purchase_transaction_id": "t1",
    }
    body = _preview(client, admin_headers, "assets", "a1").json()
    assert body["source"] == "asset" and body["id"] == "a1"
    assert body["transaction_id"] == "t1" and body["asset_id"] == "a1"
    assert body["text"] == "Velo Lena" and body["amount_cents"] == 89900 and body["date"] == "2026-09-14"
    assert body["items"] == []
    assert [r["id"] for r in body["receipts"]] == ["f1", "f2"]
    assert body["suggested_owner_id"] == lena[1]

    family_budget.assets["a2"] = {
        "id": "a2",
        "name": "Waschmaschine",
        "price_cents": 120000,
        "purchase_date": None,
        "owner_hub_id": lena[2],
        "common": True,
        "purchase_transaction_id": None,
    }
    body = _preview(client, admin_headers, "assets", "a2").json()
    assert body["suggested_owner_id"] is None and body["transaction_id"] is None and body["receipts"] == []


def test_preview_booking_carries_its_asset(client, admin_headers, lena, booking):
    booking["asset_id"] = "a1"
    assert _preview(client, admin_headers, "transactions", "t1").json()["asset_id"] == "a1"


def test_preview_shows_existing_links(client, admin_headers, lena, booking):
    made = _import(client, admin_headers, [{"name": "Velo", "budget_item_id": "i1"}])
    assert made.status_code == 201, made.text
    thing = made.json()["things"][0]
    body = _preview(client, admin_headers, "transactions", "t1").json()
    assert body["links"] == {"visible": [{"id": thing["id"], "name": "Velo"}], "hidden": 0}


def test_preview_hides_unseen_links(client, admin_headers, lena, booking):
    made = _import(client, lena[0], [{"name": "Tagebuch", "owner_id": lena[1], "visibility": "ONLY_ME"}])
    assert made.status_code == 201, made.text
    body = _preview(client, admin_headers, "transactions", "t1").json()
    assert body["links"] == {"visible": [], "hidden": 1}


def test_create_two_things_from_lines_copies_receipt_to_each(client, admin_headers, lena, booking, db):
    admin_id = client.get("/api/me", headers=admin_headers).json()["id"]
    response = _import(
        client,
        admin_headers,
        [
            {
                "name": "Velo",
                "owner_id": lena[1],
                "visibility": "PARENTS",
                "price_cents": 89900,
                "budget_item_id": "i1",
            },
            {"name": "Veloschloss", "visibility": "ALL", "price_cents": 2000, "budget_item_id": "i1"},
        ],
    )
    assert response.status_code == 201, response.text
    out = response.json()["things"]
    assert [t["name"] for t in out] == ["Velo", "Veloschloss"]
    for answered in out:
        assert answered["budget_linked"] is True
        assert [a["kind"] for a in answered["attachments"]] == ["RECEIPT"]
        assert answered["attachments"][0]["filename"] == "quittung-velo.pdf"
    things = _things(db)
    assert len(things) == 2
    stored = []
    for thing in things:
        assert thing.budget_transaction_id == "t1" and thing.budget_item_id == "i1" and thing.budget_asset_id is None
        assert thing.price_entered_by == admin_id
        (attachment,) = thing.attachments
        assert attachment.kind == models.AttachmentKind.RECEIPT and attachment.uploaded_by == admin_id
        content = client.get(f"/api/attachments/{attachment.id}", headers=admin_headers)
        assert content.status_code == 200, content.text
        stored.append(content.content)
    assert stored == [PDF, PDF]


def test_create_from_asset_sets_both_ids(client, admin_headers, lena, booking, family_budget, db):
    booking["asset_id"] = "a1"
    family_budget.assets["a1"] = {
        "id": "a1",
        "name": "Velo Lena",
        "price_cents": 89900,
        "purchase_date": "2026-09-14",
        "owner_hub_id": lena[2],
        "common": False,
        "purchase_transaction_id": "t1",
    }
    response = _import(client, admin_headers, [{"name": "Velo"}], source="asset", key="a1")
    assert response.status_code == 201, response.text
    (thing,) = _things(db)
    assert thing.budget_asset_id == "a1" and thing.budget_transaction_id == "t1"
    assert len(thing.attachments) == 1


def test_stale_item_id_ignored(client, admin_headers, lena, booking, db):
    response = _import(client, admin_headers, [{"name": "Velo", "budget_item_id": "i-old"}])
    assert response.status_code == 201, response.text
    (thing,) = _things(db)
    assert thing.budget_item_id is None and thing.budget_transaction_id == "t1"


def test_child_with_jugendlohn_own_booking(client, admin_headers, lena, booking, db):
    headers, lena_id, _ = lena
    response = _import(client, headers, [{"name": "Velo", "owner_id": lena_id, "price_cents": 89900}])
    assert response.status_code == 201, response.text
    thing_id = response.json()["things"][0]["id"]
    seen = client.get(f"/api/things/{thing_id}", headers=headers).json()
    assert seen["price_cents"] == 89900
    assert [a["kind"] for a in seen["attachments"]] == ["RECEIPT"]

    admin_id = client.get("/api/me", headers=admin_headers).json()["id"]
    before = len(_things(db))
    response = _import(client, headers, [{"name": "Velo", "owner_id": admin_id}])
    assert response.status_code == 403 and response.json()["detail"] == "own_things_only"
    assert len(_things(db)) == before


def test_child_checked_before_any_is_made(client, lena, booking, db, tmp_path):
    headers, lena_id, _ = lena
    response = _import(client, headers, [{"name": "Velo", "owner_id": lena_id}, {"name": "Pumpe"}])
    assert response.status_code == 403 and response.json()["detail"] == "own_things_only"
    assert _things(db) == [] and _stored_files(tmp_path) == []


def test_refused_by_budget(client, admin_headers, lena, booking, family_budget, db):
    assert _preview(client, admin_headers, "transactions", "missing").json()["detail"] == "budget_not_found"
    assert _preview(client, admin_headers, "assets", "missing").status_code == 404
    response = _import(client, admin_headers, [{"name": "Velo"}], key="missing")
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_found"
    # A child the budget doesn't show the booking to
    family_budget.allowed_tokens["t1"] = {"tok-Admin"}
    response = _import(client, lena[0], [{"name": "Velo", "owner_id": lena[1]}])
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_found"
    assert _things(db) == []


def test_budget_down_nothing_left(client, admin_headers, lena, booking, db, tmp_path, monkeypatch):
    fake = budget.client.transport

    def receipts_down(url, headers):
        if "/attachments/" in url:
            raise budget.BudgetUnavailable("timeout")
        return fake(url, headers)

    monkeypatch.setattr(budget.client, "transport", receipts_down)
    response = _import(client, admin_headers, [{"name": "Velo"}, {"name": "Pumpe"}])
    assert response.status_code == 503 and response.json()["detail"] == "budget_unavailable"
    assert _things(db) == [] and _stored_files(tmp_path) == []


def test_failure_while_creating_leaves_nothing(client, admin_headers, lena, booking, family_budget, db, tmp_path):
    """The PDF is stored for the first thing, then the picture turns out unreadable: the thing and its file go."""
    booking["attachments"] = [RECEIPT_PDF, {"id": "f3", "filename": "foto.jpg", "content_type": "image/jpeg"}]
    family_budget.files["f3"] = (b"not a picture", "image/jpeg")
    response = _import(client, admin_headers, [{"name": "Velo"}, {"name": "Pumpe"}])
    assert response.status_code == 400 and response.json()["detail"] == "file_unreadable"
    assert _things(db) == [] and _stored_files(tmp_path) == []
    assert db.query(models.Attachment).count() == 0


def test_images_copied(client, admin_headers, lena, booking, family_budget, db):
    booking["attachments"] = [{"id": "f3", "filename": "kassenzettel.jpg", "content_type": "image/jpeg"}]
    family_budget.files["f3"] = (image_bytes(), "image/jpeg")
    response = _import(client, admin_headers, [{"name": "Velo"}])
    assert response.status_code == 201, response.text
    (attachment,) = response.json()["things"][0]["attachments"]
    assert attachment["kind"] == "RECEIPT" and attachment["filename"] == "kassenzettel.jpg"


def test_outside_refused(client, admin_headers, lena, booking, family_budget):
    family_budget.calls.clear()
    for source in ("transactions", "assets"):
        response = _preview(client, outside(), source, "t1")
        assert response.status_code == 403 and response.json()["detail"] == "not_from_outside"
    response = _import(client, outside(), [{"name": "Velo"}])
    assert response.status_code == 403 and response.json()["detail"] == "not_from_outside"
    assert family_budget.calls == []


def test_not_configured(client, admin_headers, lena, booking, monkeypatch):
    monkeypatch.setenv("BUDGET_URL", "")
    response = _preview(client, admin_headers, "transactions", "t1")
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_configured"
    response = _import(client, admin_headers, [{"name": "Velo"}])
    assert response.status_code == 404 and response.json()["detail"] == "budget_not_configured"


def test_token_forwarded(client, lena, booking, family_budget):
    headers, lena_id, _ = lena
    family_budget.calls.clear()
    assert _preview(client, headers, "transactions", "t1").status_code == 200
    response = _import(client, headers, [{"name": "Velo", "owner_id": lena_id}])
    assert response.status_code == 201, response.text
    assert family_budget.calls
    assert all(h["Authorization"] == "Bearer tok-Lena" for _, h in family_budget.calls)


def test_things_limit(client, admin_headers, booking):
    assert _import(client, admin_headers, []).status_code == 422
    assert _import(client, admin_headers, [{"name": f"Ding {n}"} for n in range(21)]).status_code == 422


def test_ids_stay_one_path_segment(family_budget):
    family_budget.files["f1"] = (PDF, "application/pdf")
    with pytest.raises(budget.BudgetRefused):
        budget.client.transaction("tok-Admin", "../../attachments/f1")
    assert family_budget.calls[-1][0] == "http://budget.test/api/v1/inventory/transactions/..%2F..%2Fattachments%2Ff1"
    with pytest.raises(budget.BudgetRefused):
        budget.client.asset("tok-Admin", "..")


@pytest.fixture
def private_purchase(family_budget, lena, booking):
    """A common investment bought from the other parent's own account: the Admin sees the asset, not the booking."""
    family_budget.assets["a3"] = {
        "id": "a3",
        "name": "Waschmaschine",
        "price_cents": 120000,
        "purchase_date": "2026-09-14",
        "owner_hub_id": None,
        "common": True,
        "purchase_transaction_id": "t1",
    }
    family_budget.allowed_tokens["t1"] = {"tok-Other"}
    return family_budget


def test_preview_asset_without_its_booking(client, admin_headers, private_purchase, db):
    response = _preview(client, admin_headers, "assets", "a3")
    assert response.status_code == 200, response.text
    body = response.json()
    assert body["transaction_id"] is None and body["asset_id"] == "a3" and body["receipts"] == []
    assert body["amount_cents"] == 120000
    # Links by the asset alone: a thing of the booking (not of this asset) isn't one of them
    other = db.query(models.User).first()
    db.add(models.Thing(name="Velo", created_by=other.id, budget_transaction_id="t1"))
    db.commit()
    assert _preview(client, admin_headers, "assets", "a3").json()["links"] == {"visible": [], "hidden": 0}


def test_create_from_asset_without_its_booking(client, admin_headers, private_purchase, db):
    response = _import(client, admin_headers, [{"name": "Waschmaschine"}], source="asset", key="a3")
    assert response.status_code == 201, response.text
    (thing,) = _things(db)
    assert thing.budget_asset_id == "a3" and thing.budget_transaction_id is None and thing.attachments == []


def test_asset_booking_down_fails(client, admin_headers, private_purchase, db, monkeypatch):
    fake = budget.client.transport

    def booking_down(url, headers):
        if "/inventory/transactions/" in url:
            raise budget.BudgetUnavailable("timeout")
        return fake(url, headers)

    monkeypatch.setattr(budget.client, "transport", booking_down)
    assert _preview(client, admin_headers, "assets", "a3").status_code == 503
    response = _import(client, admin_headers, [{"name": "Waschmaschine"}], source="asset", key="a3")
    assert response.status_code == 503 and response.json()["detail"] == "budget_unavailable"
    assert _things(db) == []
