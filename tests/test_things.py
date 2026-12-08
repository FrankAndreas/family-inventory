"""Adding and changing things, and who may change what (spec: "Who may change what")."""

from helpers import CSRF, add_person, create_thing, login, outside


def _id(client, headers) -> int:
    return client.get("/api/me", headers=headers).json()["id"]


def _patch(client, headers, thing, **fields):
    return client.patch(f"/api/things/{thing['id']}", json=fields, headers={**headers, **CSRF})


def _refused(response, status, code):
    assert response.status_code == status, response.text
    assert response.json()["detail"] == code


def test_create_with_all_fields_round_trips(client):
    a = login(client)
    admin_id = _id(client, a)
    sent = {
        "name": "Kaffeemaschine",
        "manufacturer": "Beispiel AG",
        "model": "Barista 3000",
        "shop": "Testladen",
        "location": "Küche",
        "notes": "Filter XY-12, https://example.com/filter",
        "owner_id": admin_id,
        "visibility": "PARENTS",
        "purchase_date": "2026-03-14",
        "price_cents": 49900,
        "price_public": True,
        "warranty_until": "2028-03-14",
        "fields": [{"label": "Seriennummer", "value": "SN-0042"}, {"label": "Farbe", "value": "Rot"}],
    }
    created = create_thing(client, a, **sent)
    got = client.get(f"/api/things/{created['id']}", headers=a).json()
    assert got == created
    for key, value in sent.items():
        assert got[key] == value, key
    assert got["owner_name"] == "Admin" and got["owner_removed"] is False
    assert got["price_entered_by"] == admin_id and got["price_hidden"] is False
    assert got["created_by"] == admin_id and got["disposed_on"] is None and got["cover_id"] is None
    assert got["created_at"] and got["updated_at"]
    assert "deleted_at" not in got


def test_household_thing_by_default(client):
    created = create_thing(client, login(client), name="Staubsauger")
    assert created["owner_id"] is None and created["owner_name"] is None and created["owner_removed"] is False
    assert created["visibility"] == "ALL" and created["fields"] == []
    assert created["price_cents"] is None and created["price_entered_by"] is None


def test_patch_changes_only_what_was_sent(client):
    a = login(client)
    thing = create_thing(client, a, name="Bohrmaschine", manufacturer="Beispiel", price_cents=9900)
    changed = _patch(client, a, thing, location="Keller")
    assert changed.status_code == 200
    body = changed.json()
    assert body["location"] == "Keller" and body["manufacturer"] == "Beispiel" and body["price_cents"] == 9900


def test_patch_replaces_fields(client):
    a = login(client)
    thing = create_thing(client, a, name="Velo", fields=[{"label": "Rahmennummer", "value": "RN-1"}])
    changed = _patch(client, a, thing, fields=[{"label": "Farbe", "value": "Blau"}, {"label": "Grösse", "value": "M"}])
    assert changed.json()["fields"] == [{"label": "Farbe", "value": "Blau"}, {"label": "Grösse", "value": "M"}]
    # Not sent: the list stays
    assert _patch(client, a, thing, notes="Neu").json()["fields"] == changed.json()["fields"]
    emptied = _patch(client, a, thing, fields=[]).json()
    assert emptied["fields"] == [] and emptied["updated_at"] > thing["updated_at"]


def test_patch_sets_a_value_back_to_empty(client):
    a = login(client)
    thing = create_thing(client, a, name="Velo", shop="Velohändler", price_cents=50000)
    changed = _patch(client, a, thing, shop=None, price_cents=None).json()
    assert changed["shop"] is None and changed["price_cents"] is None and changed["price_entered_by"] is None


def test_child_creates_own_things(client):
    c = add_person("Kim")
    kim_id = _id(client, c)
    created = create_thing(client, c, name="Lego Burg", owner_id=kim_id, visibility="ONLY_ME", price_cents=8990)
    assert created["owner_id"] == kim_id and created["price_cents"] == 8990 and created["price_entered_by"] == kim_id


def test_child_cant_create_for_someone_else(client):
    a, c = login(client), add_person("Kim")
    refused = client.post("/api/things", json={"name": "Fremdes", "owner_id": _id(client, a)}, headers={**c, **CSRF})
    _refused(refused, 403, "own_things_only")


def test_child_cant_create_a_household_thing(client):
    c = add_person("Kim")
    _id(client, c)
    _refused(client.post("/api/things", json={"name": "Sofa"}, headers={**c, **CSRF}), 403, "own_things_only")


def test_child_cant_set_price_public(client):
    c = add_person("Kim")
    kim_id = _id(client, c)
    refused = client.post(
        "/api/things", json={"name": "Velo", "owner_id": kim_id, "price_public": True}, headers={**c, **CSRF}
    )
    _refused(refused, 403, "parents_only")
    thing = create_thing(client, c, name="Velo", owner_id=kim_id, price_cents=30000)
    _refused(_patch(client, c, thing, price_public=True), 403, "parents_only")


def test_child_adds_a_thing_with_the_pages_payload(client):
    """Exactly what the page's form sends for a child (thingForm.toNew): the switch as it is, off, is no change."""
    c = add_person("Kim")
    kim_id = _id(client, c)
    payload = {
        "name": "Trottinett",
        "manufacturer": None,
        "model": None,
        "shop": None,
        "location": "Keller",
        "notes": None,
        "owner_id": kim_id,
        "visibility": "ALL",
        "purchase_date": "2026-11-20",
        "price_cents": 12000,
        "price_public": False,
        "warranty_until": "2028-11-20",
        "fields": [],
    }
    created = client.post("/api/things", json=payload, headers={**c, **CSRF})
    assert created.status_code == 201, created.text
    body = created.json()
    assert body["price_cents"] == 12000 and body["price_public"] is False and body["price_entered_by"] == kim_id
    # Sending the switch as it is on a change is no change either; turning it on stays the parents'
    assert _patch(client, c, body, name="Mein Trottinett", price_public=False).status_code == 200


def test_only_parents_change_the_owner(client):
    a, c = login(client), add_person("Kim")
    admin_id, kim_id = _id(client, a), _id(client, c)
    thing = create_thing(client, c, name="Velo", owner_id=kim_id)
    _refused(_patch(client, c, thing, owner_id=admin_id), 403, "parents_only")
    _refused(_patch(client, c, thing, owner_id=None), 403, "parents_only")
    # Sending the owner it has is no change
    assert _patch(client, c, thing, owner_id=kim_id, name="Mein Velo").status_code == 200
    moved = _patch(client, a, thing, owner_id=admin_id)
    assert moved.status_code == 200 and moved.json()["owner_id"] == admin_id


def test_child_changes_own_thing_a_parent_added(client):
    a, c = login(client), add_person("Kim")
    kim_id = _id(client, c)
    thing = create_thing(client, a, name="Lego Zug", owner_id=kim_id)
    changed = _patch(client, c, thing, visibility="ONLY_ME")
    assert changed.status_code == 200 and changed.json()["visibility"] == "ONLY_ME"
    # Now the parents no longer see it
    assert client.get(f"/api/things/{thing['id']}", headers=a).status_code == 404


def test_child_cant_change_what_isnt_theirs(client):
    a, c = login(client), add_person("Kim")
    _id(client, c)
    thing = create_thing(client, a, name="Waschmaschine", visibility="ALL")
    _refused(_patch(client, c, thing, notes="kaputt"), 403, "parents_only")


def test_changing_a_hidden_thing_is_404(client):
    a, b = login(client), add_person("Robin", "PARENT")
    robin_id = _id(client, b)
    thing = create_thing(client, b, name="Geschenk", owner_id=robin_id, visibility="ONLY_ME")
    _refused(_patch(client, a, thing, notes="gefunden"), 404, "thing_not_found")


def test_household_cant_be_only_me(client):
    a = login(client)
    refused = client.post("/api/things", json={"name": "Sofa", "visibility": "ONLY_ME"}, headers={**a, **CSRF})
    _refused(refused, 400, "household_not_private")
    thing = create_thing(client, a, name="Sofa")
    _refused(_patch(client, a, thing, visibility="ONLY_ME"), 400, "household_not_private")
    mine = create_thing(client, a, name="Tagebuch", owner_id=_id(client, a), visibility="ONLY_ME")
    _refused(_patch(client, a, mine, owner_id=None), 400, "household_not_private")


def test_unknown_owner_refused(client):
    a = login(client)
    refused = client.post("/api/things", json={"name": "Sofa", "owner_id": 999}, headers={**a, **CSRF})
    _refused(refused, 400, "owner_not_found")


def test_price_from_outside_refused(client):
    a = login(client)
    thing = create_thing(client, a, name="TV", price_cents=89900)
    _refused(_patch(client, outside(**CSRF), thing, price_cents=1), 403, "not_from_outside")
    _refused(_patch(client, outside(**CSRF), thing, price_public=True), 403, "not_from_outside")
    created = client.post("/api/things", json={"name": "Radio", "price_cents": 5000}, headers=outside(**CSRF))
    _refused(created, 403, "not_from_outside")
    assert client.get(f"/api/things/{thing['id']}", headers=a).json()["price_cents"] == 89900


def test_outside_patch_keeps_the_price(client):
    a = login(client)
    thing = create_thing(client, a, name="TV", price_cents=89900)
    changed = _patch(client, outside(**CSRF), thing, location="Stube")
    assert changed.status_code == 200 and changed.json()["price_cents"] is None
    seen = client.get(f"/api/things/{thing['id']}", headers=a).json()
    assert seen["price_cents"] == 89900 and seen["location"] == "Stube"


def test_outside_patch_needs_the_header(client):
    thing = create_thing(client, login(client), name="TV")
    refused = client.patch(f"/api/things/{thing['id']}", json={"location": "Stube"}, headers=outside())
    _refused(refused, 403, "csrf")


def test_name_is_required(client):
    a = login(client)
    assert client.post("/api/things", json={"name": "  "}, headers={**a, **CSRF}).status_code == 422
    thing = create_thing(client, a, name="Velo")
    assert _patch(client, a, thing, name=None).status_code == 422


def test_outside_a_child_learns_nothing_from_the_price_switch(client):
    # Issue #3: the switch as stored was dropped as a no-op even from outside, so 200 or 403 told whether it was on
    a, c = login(client), add_person("Kim")
    kim_id = _id(client, c)
    off = create_thing(client, a, name="Velo", owner_id=kim_id)
    on = create_thing(client, a, name="Helm", owner_id=kim_id, price_public=True)
    for thing in (off, on):
        for value in (True, False):
            _refused(_patch(client, outside("Kim", **CSRF), thing, price_public=value), 403, "not_from_outside")
