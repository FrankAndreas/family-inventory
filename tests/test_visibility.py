"""Who sees which thing, and its price (spec: "Who sees what"). Invented people and things only."""

import pytest
from helpers import CSRF, add_person, create_thing, login, outside, remove_from_hub

VIEWERS = ["parent_a", "parent_b", "child_c", "child_d", "outside_a"]

# thing -> the viewers who see it (everyone else gets 404)
SEEN_BY = {
    "household_all": {"parent_a", "parent_b", "child_c", "child_d", "outside_a"},
    "household_parents": {"parent_a", "parent_b", "outside_a"},
    "a_only_me": {"parent_a", "outside_a"},
    "c_all": {"parent_a", "parent_b", "child_c", "child_d", "outside_a"},
    "c_parents": {"parent_a", "parent_b", "child_c", "outside_a"},
    "c_only_me": {"child_c"},
}


@pytest.fixture
def family(client):
    a = login(client)
    b, c, d = add_person("Robin", "PARENT"), add_person("Kim"), add_person("Noa")
    ids = {name: client.get("/api/me", headers=h).json()["id"] for name, h in {"a": a, "c": c}.items()}
    login(client, "Robin"), login(client, "Noa")
    things = {
        "household_all": create_thing(client, a, name="Waschmaschine", visibility="ALL"),
        "household_parents": create_thing(client, a, name="Tresor", visibility="PARENTS"),
        "a_only_me": create_thing(client, a, name="Tagebuch", owner_id=ids["a"], visibility="ONLY_ME"),
        "c_all": create_thing(client, c, name="Velo", owner_id=ids["c"], visibility="ALL"),
        "c_parents": create_thing(client, c, name="Gitarre", owner_id=ids["c"], visibility="PARENTS"),
        "c_only_me": create_thing(client, c, name="Schatzkiste", owner_id=ids["c"], visibility="ONLY_ME"),
    }
    viewers = {"parent_a": a, "parent_b": b, "child_c": c, "child_d": d, "outside_a": outside()}
    return viewers, things


@pytest.mark.parametrize("thing", list(SEEN_BY))
@pytest.mark.parametrize("viewer", VIEWERS)
def test_who_sees_what(client, family, viewer, thing):
    viewers, things = family
    response = client.get(f"/api/things/{things[thing]['id']}", headers=viewers[viewer])
    expected = 200 if viewer in SEEN_BY[thing] else 404
    assert response.status_code == expected, (viewer, thing)
    if expected == 404:
        # Hidden things are "not found", so their existence isn't confirmed
        assert response.json()["detail"] == "thing_not_found"


def test_an_unknown_thing_is_404(client):
    response = client.get("/api/things/no-such-thing", headers=login(client))
    assert response.status_code == 404 and response.json()["detail"] == "thing_not_found"


def test_gift_price_hidden_from_the_child(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Lego Zug", owner_id=kim_id, visibility="ALL", price_cents=12990)
    seen = client.get(f"/api/things/{thing['id']}", headers=c).json()
    assert seen["price_hidden"] is True and seen["price_cents"] is None
    assert seen["price_entered_by"] is None and seen["price_public"] is False


def test_price_public_shows_the_price_to_everyone_who_sees_the_thing(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Trampolin", visibility="ALL", price_cents=39900, price_public=True)
    seen = client.get(f"/api/things/{thing['id']}", headers=c).json()
    assert seen["price_hidden"] is False and seen["price_cents"] == 39900


def test_own_price_stays_visible_to_the_child(client):
    c = add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Velo", owner_id=kim_id, visibility="ONLY_ME", price_cents=45000)
    assert client.get(f"/api/things/{thing['id']}", headers=c).json()["price_cents"] == 45000


def test_child_adds_the_price_of_their_own_thing_later(client):
    c = add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Skateboard", owner_id=kim_id, visibility="ALL")
    assert thing["price_hidden"] is False
    url = f"/api/things/{thing['id']}"
    added = client.patch(url, json={"price_cents": 7900}, headers={**c, **CSRF})
    assert added.status_code == 200, added.text
    assert added.json()["price_cents"] == 7900 and added.json()["price_entered_by"] == kim_id
    # Clearing the price doesn't lock the child out: they can enter it again
    cleared = client.patch(url, json={"price_cents": None}, headers={**c, **CSRF})
    assert cleared.status_code == 200 and cleared.json()["price_hidden"] is False
    again = client.patch(url, json={"price_cents": 8500}, headers={**c, **CSRF})
    assert again.status_code == 200, again.text
    assert client.get(url, headers=c).json()["price_cents"] == 8500


def test_child_cant_price_a_gift_without_one(client):
    """A parent's thing for the child: its price is the parents', also while it has none."""
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Puppenhaus", owner_id=kim_id, visibility="ALL")
    assert client.get(f"/api/things/{thing['id']}", headers=c).json()["price_hidden"] is True
    refused = client.patch(f"/api/things/{thing['id']}", json={"price_cents": 1}, headers={**c, **CSRF})
    assert refused.status_code == 403 and refused.json()["detail"] == "parents_only"


def test_a_parents_price_on_the_childs_thing_is_hidden_from_the_child(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Gitarre", owner_id=kim_id, visibility="ALL")
    set_by_parent = client.patch(f"/api/things/{thing['id']}", json={"price_cents": 29900}, headers={**a, **CSRF})
    assert set_by_parent.status_code == 200
    seen = client.get(f"/api/things/{thing['id']}", headers=c).json()
    assert seen["price_hidden"] is True and seen["price_cents"] is None


def test_outside_never_gets_the_price(client):
    thing = create_thing(client, login(client), name="TV", visibility="ALL", price_cents=89900, price_public=True)
    seen = client.get(f"/api/things/{thing['id']}", headers=outside()).json()
    assert seen["price_cents"] is None and seen["price_hidden"] is True and seen["price_entered_by"] is None


def test_child_patch_keeps_the_hidden_price(client):
    a, c = login(client), add_person("Kim")
    admin_id = client.get("/api/me", headers=a).json()["id"]
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Lego Zug", owner_id=kim_id, visibility="ALL", price_cents=12990)
    changed = client.patch(f"/api/things/{thing['id']}", json={"notes": "Anleitung im Schrank"}, headers={**c, **CSRF})
    assert changed.status_code == 200, changed.text
    assert changed.json()["notes"] == "Anleitung im Schrank" and changed.json()["price_cents"] is None
    seen = client.get(f"/api/things/{thing['id']}", headers=a).json()
    assert seen["price_cents"] == 12990 and seen["price_entered_by"] == admin_id
    assert seen["notes"] == "Anleitung im Schrank"


def test_child_cant_overwrite_the_hidden_price(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Lego Zug", owner_id=kim_id, visibility="ALL", price_cents=12990)
    refused = client.patch(f"/api/things/{thing['id']}", json={"price_cents": 1}, headers={**c, **CSRF})
    assert refused.status_code == 403 and refused.json()["detail"] == "parents_only"
    assert client.get(f"/api/things/{thing['id']}", headers=a).json()["price_cents"] == 12990


def test_removed_owner_only_me_becomes_parents(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Schatzkiste", owner_id=kim_id, visibility="ONLY_ME")
    assert client.get(f"/api/things/{thing['id']}", headers=a).status_code == 404
    remove_from_hub("Kim")
    seen = client.get(f"/api/things/{thing['id']}", headers=a)
    assert seen.status_code == 200
    assert seen.json()["visibility"] == "PARENTS" and seen.json()["owner_removed"] is True
    assert seen.json()["owner_name"] == "Kim"


def test_the_query_says_what_can_see_says(client, family, db):
    """visible_things (SQL, for lists and search) and can_see (one thing) must agree, also for the bin."""
    from app import auth, models, visibility
    from app.timeutil import utcnow

    viewers, things = family
    db.get(models.Thing, things["household_all"]["id"]).deleted_at = utcnow()
    db.get(models.Thing, things["c_only_me"]["id"]).deleted_at = utcnow()
    db.commit()
    names = {"parent_a": "Admin", "parent_b": "Robin", "child_c": "Kim", "child_d": "Noa", "outside_a": "Admin"}
    for viewer_key, name in names.items():
        user = db.query(models.User).filter_by(name=name).one()
        viewer = auth.Viewer(user, outside=viewer_key == "outside_a")
        listed = {t.id for t in db.scalars(visibility.visible_things(db, viewer))}
        binned = {t.id for t in db.scalars(visibility.visible_things(db, viewer, deleted=True))}
        expected = {things[key]["id"] for key, seen_by in SEEN_BY.items() if viewer_key in seen_by}
        deleted = {things["household_all"]["id"], things["c_only_me"]["id"]}
        assert listed == expected - deleted, viewer_key
        assert binned == expected & deleted, viewer_key
        assert listed == {t.id for t in db.query(models.Thing) if visibility.can_see(viewer, t)}, viewer_key


def test_back_in_the_hub_the_thing_stays_parents(client, family_hub):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Schatzkiste", owner_id=kim_id, visibility="ONLY_ME")
    remove_from_hub("Kim")
    assert client.get(f"/api/things/{thing['id']}", headers=a).status_code == 200
    family_hub.give_access("Kim")
    assert client.get("/api/me", headers=c).json()["id"] == kim_id
    seen = client.get(f"/api/things/{thing['id']}", headers=c).json()
    assert seen["visibility"] == "PARENTS" and seen["owner_removed"] is False


def test_a_removed_person_gets_nothing_new(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    remove_from_hub("Kim")
    login(client)  # the next request sees the hub without Kim
    refused = client.post("/api/things", json={"name": "Puzzle", "owner_id": kim_id}, headers={**a, **CSRF})
    assert refused.status_code == 400 and refused.json()["detail"] == "owner_not_found"


def test_a_removed_owners_thing_cant_be_hidden_again(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Puzzle", owner_id=kim_id, visibility="ALL")
    remove_from_hub("Kim")
    refused = client.patch(f"/api/things/{thing['id']}", json={"visibility": "ONLY_ME"}, headers={**a, **CSRF})
    assert refused.status_code == 400 and refused.json()["detail"] == "owner_removed"
    assert client.get(f"/api/things/{thing['id']}", headers=a).json()["visibility"] == "ALL"
    # Other changes to the removed person's thing go on
    changed = client.patch(f"/api/things/{thing['id']}", json={"visibility": "PARENTS"}, headers={**a, **CSRF})
    assert changed.status_code == 200 and changed.json()["visibility"] == "PARENTS"
