"""Logging in through the family hub, and the people the hub gives the inventory. Invented people."""

import threading
import time
from dataclasses import replace

import fake_hub
import pytest
from helpers import ADMIN, CSRF, add_person, bearer, login, remove_from_hub

from app import auth, database, hub, hub_people, models


def me(client, headers=None, **kwargs):
    return client.get("/api/me", headers=headers, **kwargs)


def names(client, headers):
    return [u["name"] for u in client.get("/api/users", headers=headers).json()]


# Logging in


def test_no_login_401(client):
    response = me(client)
    assert response.status_code == 401 and response.json()["detail"] == "not_logged_in"


def test_unknown_token_401(client):
    assert me(client, bearer("tok-nobody")).status_code == 401


def test_cookie_login_needs_the_header_for_changes(client, change_route):
    client.cookies.set("hub_session", fake_hub.token(ADMIN))
    assert me(client).json()["name"] == ADMIN
    # Another site could make the browser send the cookie, but not this header
    refused = client.post(change_route)
    assert refused.status_code == 403 and refused.json()["detail"] == "csrf"
    assert client.post(change_route, headers=CSRF).status_code == 200


def test_no_access_403(client, family_hub):
    family_hub.add("Max", "PARENT", access=False)
    response = me(client, bearer(fake_hub.token("Max")))
    assert response.status_code == 403 and response.json()["detail"] == "no_access"


def test_hub_down_503(client, family_hub):
    headers = login(client)
    family_hub.down = True
    hub.client.forget()
    response = me(client, headers)
    assert response.status_code == 503 and response.json()["detail"] == "hub_unavailable"


def test_no_login_through_the_tunnel(client):
    # Home only: Cloudflare sets this on everything through its tunnel
    response = me(client, {**bearer(fake_hub.token(ADMIN)), "Cf-Connecting-Ip": "203.0.113.7"})
    assert response.status_code == 401


def test_config(client, monkeypatch):
    monkeypatch.setenv("HUB_PUBLIC_URL", "https://home.local.example.ch")
    monkeypatch.setenv("DEFAULT_LANGUAGE", "en")
    assert client.get("/api/config").json() == {
        "hub_public_url": "https://home.local.example.ch",
        "logout_url": "https://home.local.example.ch/logout",
        "default_language": "en",
    }
    outside = client.get("/api/config", headers={"Cf-Connecting-Ip": "203.0.113.7"}).json()
    assert outside["logout_url"] == "/cdn-cgi/access/logout"


# The people from the hub


def test_me_has_what_the_page_needs(client):
    assert me(client, login(client)).json() == {
        "id": 1,
        "name": ADMIN,
        "role": "PARENT",
        "language": "de",
        "theme": "aurora",
        "outside": False,
    }


def test_a_child_is_a_child(client):
    assert me(client, add_person("Lena")).json()["role"] == "CHILD"


def test_new_person_name_role_language_from_the_hub(client, family_hub):
    family_hub.add("Lena", "CHILD", language="en")
    found = me(client, login(client, "Lena")).json()
    assert (found["name"], found["role"], found["language"]) == ("Lena", "CHILD", "en")


def test_theme_follows_the_hub(client, family_hub):
    family_hub.add("Lena", "CHILD")
    assert me(client, login(client, "Lena")).json()["theme"] == "aurora"
    # Passed on as the hub sends it: the page decides what it can show
    family_hub.set_theme("Lena", "daely")
    assert me(client, login(client, "Lena")).json()["theme"] == "daely"


def test_rename_and_role_follow_the_hub(client, family_hub):
    lena = me(client, add_person("Lena")).json()
    family_hub.rename("Lena", "Lea")
    family_hub.set_role("Lea", "PARENT")
    found = me(client, login(client, "Lea")).json()
    assert (found["id"], found["name"], found["role"]) == (lena["id"], "Lea", "PARENT")


def test_everyone_logged_in_lists_the_people(client):
    # The owner picker: a child sees them too, without the removed ones
    add_person("Lena")
    found = client.get("/api/users", headers=login(client, "Lena")).json()
    assert [(u["name"], u["role"]) for u in found] == [(ADMIN, "PARENT"), ("Lena", "CHILD")]
    assert set(found[0]) == {"id", "name", "role"}


def test_removed_person_hidden_and_back(client, family_hub):
    add_person("Lena")
    admin = login(client)
    assert "Lena" in names(client, admin)
    remove_from_hub("Lena")
    assert "Lena" not in names(client, admin)
    with database.SessionLocal() as db:
        assert db.query(models.User).filter(models.User.name == "Lena").one().is_active is False
    family_hub.give_access("Lena")
    assert "Lena" in names(client, admin)


def test_the_people_list_asks_the_hub_now(client, family_hub):
    # Someone opening the owner picker sees the hub's current state, not the one of up to a minute ago
    admin = login(client)
    add_person("Lena")
    assert "Lena" in names(client, admin)
    family_hub.access.discard("Lena")  # changed in the hub, without the app hearing about it
    assert "Lena" not in names(client, admin)


def test_a_removed_persons_name_can_be_taken_by_someone_new(client, family_hub):
    add_person("Lena")
    admin = login(client)
    names(client, admin)
    remove_from_hub("Lena")
    names(client, admin)
    family_hub.people.pop("Lena")
    family_hub.add("Lena", "PARENT")
    assert names(client, admin).count("Lena") == 1


def test_default_language_for_the_no_access_page(client, monkeypatch):
    monkeypatch.setenv("DEFAULT_LANGUAGE", "en")
    assert client.get("/api/config").json()["default_language"] == "en"


# Someone who only opens the inventory never opens the hub, which renews a login. In its last week the hub says so,
# and the page sends the browser through the hub once (frontend api.ts)
def test_a_login_in_its_last_week_is_renewed_through_the_hub(client, family_hub):
    assert "X-Hub-Renew" not in me(client, bearer(fake_hub.token(ADMIN))).headers
    family_hub.renewing.add(ADMIN)
    hub.client.forget()
    assert me(client, bearer(fake_hub.token(ADMIN))).headers["X-Hub-Renew"] == "1"


# A hub that stops answering just as someone's role changed is a 503, not an error 500
def test_hub_gone_while_the_role_changes(client, family_hub, monkeypatch):
    me(client, add_person("Mama", "PARENT"))
    family_hub.set_role("Mama", "CHILD")
    hub_people.refresh(database.SessionLocal(), hub.Login(fake_hub.token(ADMIN)))

    def people_down(path, headers):
        if path.endswith("/people"):
            raise hub.HubUnavailable("down")
        return family_hub(path, headers)

    monkeypatch.setattr(hub.client, "transport", people_down)
    with database.SessionLocal() as db:
        db.query(models.User).filter(models.User.name == "Mama").update({"role": models.UserRole.PARENT})
        db.commit()
    response = me(client, bearer(fake_hub.token("Mama")))
    assert response.status_code == 503 and response.json()["detail"] == "hub_unavailable"


# The first requests of someone given access come together; the one that finds another refreshing waits for it
# instead of answering "no access"
def test_a_new_persons_requests_at_the_same_moment(client, family_hub):
    family_hub.add("Mia", "CHILD")
    with hub_people._lock:
        hub_people._running = True

    def the_other_request():
        time.sleep(0.2)
        with database.SessionLocal() as db:
            hub_people._apply(db, hub.client.fetch_people(hub.Login(fake_hub.token("Mia"))))
        with hub_people._lock:
            hub_people._running = False
            hub_people._lock.notify_all()

    other = threading.Thread(target=the_other_request)
    other.start()
    try:
        assert me(client, bearer(fake_hub.token("Mia"))).status_code == 200
    finally:
        other.join()


def test_a_hub_that_doesnt_answer_is_asked_again_only_after_a_pause(client, family_hub, monkeypatch):
    """Requests go on with the people kept here instead of each waiting for a hub that is down."""
    asked: list = []
    now = [1000.0]

    def people_down(path, headers):
        if path.endswith("/people"):
            asked.append(path)
            raise hub.HubUnavailable("down")
        return family_hub(path, headers)

    monkeypatch.setattr(hub.client, "transport", people_down)
    monkeypatch.setattr(hub_people.time, "monotonic", lambda: now[0])
    admin = hub.Login(fake_hub.token(ADMIN))
    with database.SessionLocal() as db:
        with pytest.raises(hub.HubUnavailable):
            hub_people.refresh(db, admin)
        hub_people.refresh(db, admin)
        assert len(asked) == 1
        now[0] += hub_people.BACKOFF_SECONDS + 1
        with pytest.raises(hub.HubUnavailable):
            hub_people.refresh(db, admin)
        assert len(asked) == 2


# The person's look


def set_theme_here(name, theme):
    with database.SessionLocal() as db:
        db.query(models.User).filter(models.User.name == name).one().theme = theme
        db.commit()


def test_theme_change_in_the_hub_is_seen_at_once(client, family_hub):
    # A person picks another look in the hub and comes back: the login is asked anew, but the people kept here are
    # younger than their refresh interval. Their stored theme must not win
    headers = login(client)
    assert me(client, headers).json()["theme"] == "aurora"
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="pastel")
    hub.client.forget()
    assert me(client, headers).json()["theme"] == "pastel"


def test_a_look_that_differs_during_an_outage_keeps_the_person_in(client, family_hub):
    # The kept login (or its grace answer while the hub is down) can carry an older theme than the people kept here:
    # during an outage that must not turn into "hub can't be reached"
    headers = login(client)
    set_theme_here(ADMIN, "pastel")
    family_hub.down = True
    response = me(client, headers)
    assert response.status_code == 200 and response.json()["theme"] == "pastel"


def test_a_look_the_kept_login_lags_behind_is_refreshed_once(client, family_hub, monkeypatch):
    # The people kept here already have the new theme, the login the client keeps (up to a minute, or its grace answer
    # during an outage) still the old one: one forced refresh can't settle that, so it isn't repeated on every request
    headers = login(client)
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="pastel")
    set_theme_here(ADMIN, "pastel")
    calls = []
    real = hub.client.fetch_people
    monkeypatch.setattr(hub.client, "fetch_people", lambda login_: calls.append(1) or real(login_))
    for _ in range(3):
        assert me(client, headers).status_code == 200
    assert len(calls) <= 1


def test_a_look_set_back_is_seen_at_once(client, family_hub):
    # A parent changes the look A to B in the hub: the login the person keeps still says A, one refresh is forced.
    # When they pick A again themselves, that must be forced anew, not mistaken for the old A
    headers = login(client)
    assert me(client, headers).json()["theme"] == "aurora"
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="pastel")
    set_theme_here(ADMIN, "pastel")
    assert me(client, headers).status_code == 200  # kept login lags: forced once
    hub.client.forget()
    assert me(client, headers).json()["theme"] == "pastel"  # login and people agree
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="aurora")
    hub.client.forget()
    assert me(client, headers).json()["theme"] == "aurora"


def test_a_skipped_forced_refresh_is_tried_again(client, family_hub, monkeypatch):
    # Another refresh was running and may have fetched the people from before the change: the skipped, forced one
    # must not count as done
    headers = login(client)
    assert me(client, headers).json()["theme"] == "aurora"
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="pastel")
    hub.client.forget()
    real = hub_people.refresh
    skipped = []

    def refresh(db, login_, force=False):
        if force and not skipped:
            skipped.append(1)
            return False
        return real(db, login_, force)

    monkeypatch.setattr(hub_people, "refresh", refresh)
    assert me(client, headers).status_code == 200
    assert skipped
    assert me(client, headers).json()["theme"] == "pastel"


def test_two_logins_of_one_person_dont_take_turns(client, family_hub, monkeypatch):
    # Phone and tablet: the phone's login says the look the people kept here have, the tablet's kept login an older
    # one. The phone's requests must not make the tablet's force a hub call again each time, not even with the hub down
    assert me(client, login(client)).json()["theme"] == "aurora"
    family_hub.people[ADMIN] = replace(family_hub.people[ADMIN], theme="pastel")
    set_theme_here(ADMIN, "pastel")
    hub.client.forget()
    real_session = hub.client.session
    real_people = hub.client.fetch_people
    calls = []

    def as_admin(login_):
        return hub.Login(fake_hub.token(ADMIN)) if login_.token == "tablet-tok" else login_

    def session(login_):
        found = real_session(as_admin(login_))
        if login_.token == "tablet-tok":
            found = replace(found, person=replace(found.person, theme="aurora"))
        return found

    def fetch_people(login_):
        if login_.token == "tablet-tok":
            calls.append(1)
        return real_people(as_admin(login_))

    monkeypatch.setattr(hub.client, "session", session)
    monkeypatch.setattr(hub.client, "fetch_people", fetch_people)
    phone, tablet = bearer(fake_hub.token(ADMIN)), bearer("tablet-tok")
    for _ in range(6):
        assert me(client, phone).status_code == 200
        assert me(client, tablet).status_code == 200
    assert len(calls) <= 1
    auth._forced_for.clear()
    calls.clear()
    family_hub.down = True
    for _ in range(6):
        assert me(client, phone).status_code == 200
        assert me(client, tablet).status_code == 200
    assert len(calls) <= 1
