"""Search, the list and the start page."""

from datetime import date, timedelta

from app import search
from app.models import Thing
from helpers import add_person, create_thing, login


def _names(client, headers, query=""):
    return [t["name"] for t in client.get(f"/api/things{query}", headers=headers).json()]


def test_search_finds_a_part_of_a_word(client):
    a = login(client)
    create_thing(client, a, name="Kaffeemaschine")
    create_thing(client, a, name="Toaster")
    assert _names(client, a, "?q=kaffee") == ["Kaffeemaschine"]


def test_search_ignores_accents_and_case(client):
    a = login(client)
    create_thing(client, a, name="Kühlschrank")
    assert _names(client, a, "?q=kuhlschrank") == ["Kühlschrank"]
    assert _names(client, a, "?q=KÜHLSCHRANK") == ["Kühlschrank"]


def test_search_finds_a_custom_field_value(client):
    a = login(client)
    create_thing(client, a, name="Drucker", fields=[{"label": "Seriennummer", "value": "SN-0042"}])
    create_thing(client, a, name="Lampe")
    assert _names(client, a, "?q=SN-0042") == ["Drucker"]


def test_search_needs_every_word(client):
    a = login(client)
    create_thing(client, a, name="Kaffeemaschine", location="Küche")
    create_thing(client, a, name="Kaffeemühle", location="Keller")
    assert _names(client, a, "?q=kaffee kuche") == ["Kaffeemaschine"]
    assert _names(client, a, "?q=kaffee garage") == []


def test_disposed_things_are_hidden_unless_asked(client):
    a = login(client)
    create_thing(client, a, name="Alt", disposed_on="2026-01-01")
    create_thing(client, a, name="Neu")
    assert _names(client, a) == ["Neu"]
    assert _names(client, a, "?disposed=false") == ["Neu"]
    assert _names(client, a, "?disposed=true") == ["Alt"]
    assert _names(client, a, "?disposed=all") == ["Alt", "Neu"]


def test_filter_by_owner_and_household(client):
    a = login(client)
    admin_id = client.get("/api/me", headers=a).json()["id"]
    create_thing(client, a, name="Meins", owner_id=admin_id)
    create_thing(client, a, name="Gemeinsam")
    assert _names(client, a, "?owner=household") == ["Gemeinsam"]
    assert _names(client, a, f"?owner={admin_id}") == ["Meins"]


def test_list_is_sorted_by_name_without_accents(client):
    a = login(client)
    for name in ["Zange", "Äpfelpresse", "Bohrer"]:
        create_thing(client, a, name=name)
    assert _names(client, a) == ["Äpfelpresse", "Bohrer", "Zange"]


def test_warranty_running_filter(client, today):
    a = login(client)
    create_thing(client, a, name="Läuft", warranty_until=str(today.day() + timedelta(days=5)))
    create_thing(client, a, name="Vorbei", warranty_until=str(today.day() - timedelta(days=5)))
    create_thing(client, a, name="Ohne")
    assert _names(client, a, "?warranty=running") == ["Läuft"]


def test_summary_carries_no_price(client):
    a = login(client)
    create_thing(client, a, name="Teuer", price_cents=1000)
    summary = client.get("/api/things", headers=a).json()[0]
    assert "price_cents" not in summary
    assert set(summary) == {
        "id", "name", "manufacturer", "model", "owner_id", "owner_name", "visibility",
        "warranty_until", "disposed_on", "cover_id",
    }  # fmt: skip


def test_search_and_home_skip_hidden_things(client, today):
    a, b = login(client), add_person("Robin", "PARENT")
    robin_id = client.get("/api/me", headers=b).json()["id"]
    create_thing(client, b, name="Geheimkiste", owner_id=robin_id, visibility="ONLY_ME",
                 warranty_until=str(today.day() + timedelta(days=10)))  # fmt: skip
    assert client.get("/api/things?q=geheim", headers=a).json() == []
    home = client.get("/api/home", headers=a).json()
    assert home == {"ending_soon": [], "recent": []}


def test_home_lists_ending_soon_and_the_last_six(client, today):
    a = login(client)
    for i in range(8):
        create_thing(client, a, name=f"Ding {i}")
    create_thing(client, a, name="Bald", warranty_until=str(today.day() + timedelta(days=3)))
    create_thing(client, a, name="Weg", disposed_on="2026-01-01")
    home = client.get("/api/home", headers=a).json()
    assert [t["name"] for t in home["ending_soon"]] == ["Bald"]
    assert len(home["recent"]) == 6
    assert "Weg" not in [t["name"] for t in home["recent"]]
    assert home["recent"][0]["name"] == "Bald"


def test_home_recent_is_the_same_for_things_added_at_once(client, db):
    from app import models

    a = login(client)
    made = [create_thing(client, a, name=f"Gleichzeitig {i}")["id"] for i in range(8)]
    moment = db.get(models.Thing, made[0]).created_at
    for thing_id in made:
        db.get(models.Thing, thing_id).created_at = moment
    db.commit()
    recent = [t["id"] for t in client.get("/api/home", headers=a).json()["recent"]]
    assert recent == sorted(made, reverse=True)[:6]


def test_ending_soon_window(today):
    day = date(2026, 10, 30)
    things = [
        Thing(name=n, warranty_until=day + timedelta(days=d), disposed_on=gone)
        for n, d, gone in [
            ("day0", 0, None), ("day60", 60, None), ("day61", 61, None),
            ("yesterday", -1, None), ("disposed", 5, day), ("day10", 10, None),
        ]
    ]  # fmt: skip
    things.append(Thing(name="none"))
    assert [t.name for t in search.ending_soon(things, day)] == ["day0", "day10", "day60"]
