"""Disposal, deleting and the 30-day bin. Invented people and things only."""

from datetime import datetime, timedelta

from helpers import CSRF, add_person, create_thing, login, outside, upload


def _ids(client, headers, **extra):
    """(kim's id, parent's id) so a thing can name its owner."""
    return client.get("/api/me", headers=headers).json()["id"]


def _delete(client, headers, path):
    return client.delete(path, headers={**headers, **CSRF})


def _post(client, headers, path, **body):
    return client.post(path, json=body or None, headers={**headers, **CSRF})


def _bin(client, headers):
    response = client.get("/api/bin", headers=headers)
    assert response.status_code == 200, response.text
    return response.json()


def test_deleted_thing_vanishes_and_comes_back_with_its_files(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Waschmaschine")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    assert _delete(client, admin_headers, f"/api/things/{thing['id']}").status_code == 204

    assert client.get("/api/things", headers=admin_headers).json() == []
    assert client.get("/api/home", headers=admin_headers).json()["recent"] == []
    assert client.get(f"/api/things/{thing['id']}", headers=admin_headers).status_code == 404
    assert client.get(f"/api/attachments/{photo['id']}", headers=admin_headers).status_code == 404
    assert client.get(f"/api/attachments/{photo['id']}/thumbnail", headers=admin_headers).status_code == 404

    listed = _bin(client, admin_headers)
    assert [t["id"] for t in listed["things"]] == [thing["id"]]
    assert listed["things"][0]["deleted_at"] and listed["things"][0]["purge_on"]
    assert listed["attachments"] == []  # they go with their thing

    assert _post(client, admin_headers, f"/api/bin/things/{thing['id']}/restore").status_code == 200
    back = client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()
    assert [a["id"] for a in back["attachments"]] == [photo["id"]]
    assert client.get(f"/api/attachments/{photo['id']}", headers=admin_headers).status_code == 200
    assert _bin(client, admin_headers) == {"things": [], "attachments": []}


def test_deleted_attachment_goes_to_the_bin_and_back(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Mixer")
    manual = upload(client, admin_headers, thing["id"], "MANUAL", pdf=True)
    assert _delete(client, admin_headers, f"/api/attachments/{manual['id']}").status_code == 204
    assert client.get(f"/api/attachments/{manual['id']}", headers=admin_headers).status_code == 404
    assert client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()["attachments"] == []

    listed = _bin(client, admin_headers)["attachments"]
    assert [a["id"] for a in listed] == [manual["id"]]
    assert listed[0]["thing_name"] == "Mixer" and listed[0]["deleted_at"] and listed[0]["purge_on"]

    assert _post(client, admin_headers, f"/api/bin/attachments/{manual['id']}/restore").status_code == 200
    assert client.get(f"/api/attachments/{manual['id']}", headers=admin_headers).status_code == 200


def test_attachment_of_a_deleted_thing_cannot_be_restored_alone(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Mixer")
    manual = upload(client, admin_headers, thing["id"], "MANUAL", pdf=True)
    assert _delete(client, admin_headers, f"/api/attachments/{manual['id']}").status_code == 204
    assert _delete(client, admin_headers, f"/api/things/{thing['id']}").status_code == 204
    refused = _post(client, admin_headers, f"/api/bin/attachments/{manual['id']}/restore")
    assert refused.status_code == 409 and refused.json()["detail"] == "thing_in_bin"
    # Restoring the thing leaves the separately deleted manual in the bin
    _post(client, admin_headers, f"/api/bin/things/{thing['id']}/restore")
    assert [a["id"] for a in _bin(client, admin_headers)["attachments"]] == [manual["id"]]


def test_dispose_with_the_flag_bins_photos_and_manuals_but_keeps_receipts(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Toaster")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    manual = upload(client, admin_headers, thing["id"], "MANUAL", pdf=True)
    receipt = upload(client, admin_headers, thing["id"], "RECEIPT", pdf=True)
    other = upload(client, admin_headers, thing["id"], "OTHER", pdf=True)
    client.patch(f"/api/things/{thing['id']}", json={"cover_id": photo["id"]}, headers={**admin_headers, **CSRF})

    response = _post(
        client, admin_headers, f"/api/things/{thing['id']}/dispose",
        disposed_on="2026-10-01", remove_manuals_and_photos=True,
    )
    assert response.status_code == 200, response.text
    body = response.json()
    assert body["disposed_on"] == "2026-10-01"
    assert body["cover_id"] is None  # the cover went to the bin
    assert {a["id"] for a in body["attachments"]} == {receipt["id"], other["id"]}
    assert {a["id"] for a in _bin(client, admin_headers)["attachments"]} == {photo["id"], manual["id"]}

    # Restoring the photo doesn't make it the cover again
    _post(client, admin_headers, f"/api/bin/attachments/{photo['id']}/restore")
    assert client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()["cover_id"] is None


def test_dispose_without_the_flag_keeps_the_files_and_patch_undoes_it(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Toaster")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    _post(client, admin_headers, f"/api/things/{thing['id']}/dispose",
          disposed_on="2026-10-01", remove_manuals_and_photos=False)
    seen = client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()
    assert seen["disposed_on"] == "2026-10-01" and [a["id"] for a in seen["attachments"]] == [photo["id"]]
    undone = client.patch(f"/api/things/{thing['id']}", json={"disposed_on": None}, headers={**admin_headers, **CSRF})
    assert undone.json()["disposed_on"] is None


def test_deleting_the_cover_photo_clears_the_cover(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Velo")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    client.patch(f"/api/things/{thing['id']}", json={"cover_id": photo["id"]}, headers={**admin_headers, **CSRF})
    _delete(client, admin_headers, f"/api/attachments/{photo['id']}")
    assert client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()["cover_id"] is None
    assert client.get("/api/things", headers=admin_headers).json()[0]["cover_id"] is None
    _post(client, admin_headers, f"/api/bin/attachments/{photo['id']}/restore")
    assert client.get(f"/api/things/{thing['id']}", headers=admin_headers).json()["cover_id"] is None


def test_child_deleting_a_household_thing_is_refused_hidden_one_is_not_found(client, admin_headers):
    kim = add_person("Kim")
    household = create_thing(client, admin_headers, name="Waschmaschine")
    hidden = create_thing(client, admin_headers, name="Tresor", visibility="PARENTS")
    refused = _delete(client, kim, f"/api/things/{household['id']}")
    assert refused.status_code == 403 and refused.json()["detail"] == "parents_only"
    assert _delete(client, kim, f"/api/things/{hidden['id']}").status_code == 404
    assert _delete(client, kim, "/api/things/00000000-0000-0000-0000-000000000000").status_code == 404
    shot = _post(client, kim, f"/api/things/{household['id']}/dispose",
                 disposed_on="2026-10-01", remove_manuals_and_photos=False)
    assert shot.status_code == 403
    assert client.get(f"/api/things/{household['id']}", headers=admin_headers).status_code == 200


def test_child_deletes_own_thing_and_sees_it_in_their_bin(client, admin_headers):
    kim = add_person("Kim")
    kim_id = _ids(client, kim)
    mine = create_thing(client, kim, name="Velo", owner_id=kim_id)
    assert _delete(client, kim, f"/api/things/{mine['id']}").status_code == 204
    assert [t["id"] for t in _bin(client, kim)["things"]] == [mine["id"]]
    assert [t["id"] for t in _bin(client, admin_headers)["things"]] == [mine["id"]]


def test_the_bin_lists_only_what_the_viewer_could_change(client, admin_headers):
    kim, noa = add_person("Kim"), add_person("Noa")
    kim_id = _ids(client, kim)
    parents = create_thing(client, admin_headers, name="Tresor", visibility="PARENTS")
    household = create_thing(client, admin_headers, name="Waschmaschine")
    mine = create_thing(client, kim, name="Velo", owner_id=kim_id)
    for thing in (parents, household, mine):
        _delete(client, admin_headers, f"/api/things/{thing['id']}")
    assert {t["id"] for t in _bin(client, admin_headers)["things"]} == {parents["id"], household["id"], mine["id"]}
    # Kim sees her own thing, not the household's (visible, but not hers to change) and not the parents'
    assert [t["id"] for t in _bin(client, kim)["things"]] == [mine["id"]]
    assert _bin(client, noa)["things"] == []
    # What is not theirs can't be restored either: not found
    assert _post(client, kim, f"/api/bin/things/{parents['id']}/restore").status_code == 404
    assert _post(client, kim, f"/api/bin/things/{household['id']}/restore").status_code == 404
    assert _post(client, noa, f"/api/bin/things/{mine['id']}/restore").status_code == 404


def test_child_deleting_a_parents_receipt_is_refused_but_own_files_work(client, admin_headers):
    kim = add_person("Kim")
    kim_id = _ids(client, kim)
    thing = create_thing(client, admin_headers, name="Velo", owner_id=kim_id)
    client.patch(f"/api/things/{thing['id']}", json={"price_public": True}, headers={**admin_headers, **CSRF})
    receipt = upload(client, admin_headers, thing["id"], "RECEIPT", pdf=True)
    refused = _delete(client, kim, f"/api/attachments/{receipt['id']}")
    assert refused.status_code == 403 and refused.json()["detail"] == "parents_only"
    own = upload(client, kim, thing["id"], "RECEIPT", pdf=True)
    assert _delete(client, kim, f"/api/attachments/{own['id']}").status_code == 204
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    assert _delete(client, kim, f"/api/attachments/{photo['id']}").status_code == 204


def test_a_child_cannot_delete_files_of_a_thing_they_only_see(client, admin_headers):
    kim = add_person("Kim")
    thing = create_thing(client, admin_headers, name="Waschmaschine")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    assert _delete(client, kim, f"/api/attachments/{photo['id']}").status_code == 403
    receipt = upload(client, admin_headers, thing["id"], "RECEIPT", pdf=True)
    assert _delete(client, kim, f"/api/attachments/{receipt['id']}").status_code == 404  # hidden receipt


def test_the_bin_never_lists_receipts_to_those_who_could_not_see_them(client, admin_headers):
    kim = add_person("Kim")
    kim_id = _ids(client, kim)
    thing = create_thing(client, admin_headers, name="Velo", owner_id=kim_id)  # switch off
    receipt = upload(client, admin_headers, thing["id"], "RECEIPT", pdf=True)
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    _delete(client, admin_headers, f"/api/attachments/{receipt['id']}")
    _delete(client, admin_headers, f"/api/attachments/{photo['id']}")
    assert {a["id"] for a in _bin(client, admin_headers)["attachments"]} == {receipt["id"], photo["id"]}
    assert [a["id"] for a in _bin(client, kim)["attachments"]] == [photo["id"]]
    assert [a["id"] for a in _bin(client, outside())["attachments"]] == [photo["id"]]
    assert _post(client, kim, f"/api/bin/attachments/{receipt['id']}/restore").status_code == 404
    assert _post(client, outside(), f"/api/bin/attachments/{receipt['id']}/restore").status_code == 404
    assert _post(client, outside(), f"/api/bin/attachments/{photo['id']}/restore").status_code == 200


def test_purge_at_day_31_removes_rows_and_files_at_day_29_keeps_them(client, admin_headers, db, now):
    from app import bin as bin_rules, files, models

    thing = create_thing(client, admin_headers, name="Waschmaschine")
    photo = upload(client, admin_headers, thing["id"], "PHOTO")
    kept = create_thing(client, admin_headers, name="Mixer")
    manual = upload(client, admin_headers, kept["id"], "MANUAL", pdf=True)
    _delete(client, admin_headers, f"/api/things/{thing['id']}")
    _delete(client, admin_headers, f"/api/attachments/{manual['id']}")
    deleted = now.at()

    assert bin_rules.purge(db, deleted + timedelta(days=29)) == 0
    assert files.path(photo["id"]).exists() and files.thumb_path(photo["id"]).exists()
    assert files.path(manual["id"]).exists()

    assert bin_rules.purge(db, deleted + timedelta(days=31)) == 3  # thing, its photo, the manual
    assert db.get(models.Thing, thing["id"]) is None and db.get(models.Attachment, photo["id"]) is None
    assert db.get(models.Attachment, manual["id"]) is None
    assert not files.path(photo["id"]).exists() and not files.thumb_path(photo["id"]).exists()
    assert not files.path(manual["id"]).exists()
    assert db.get(models.Thing, kept["id"]) is not None


def test_home_purges_at_most_once_an_hour(client, admin_headers, db, now):
    from app import models

    old, later = [create_thing(client, admin_headers, name=n) for n in ("Alt", "Spaeter")]
    for thing in (old, later):
        _delete(client, admin_headers, f"/api/things/{thing['id']}")
    start = now.at()
    db.get(models.Thing, old["id"]).deleted_at = start - timedelta(days=31)
    db.commit()

    client.get("/api/home", headers=admin_headers)
    assert db.get(models.Thing, old["id"]) is None
    db.expire_all()
    db.get(models.Thing, later["id"]).deleted_at = start - timedelta(days=31)
    db.commit()

    now(start + timedelta(minutes=30))
    client.get("/api/home", headers=admin_headers)
    db.expire_all()
    assert db.get(models.Thing, later["id"]) is not None
    now(start + timedelta(minutes=61))
    client.get("/api/home", headers=admin_headers)
    db.expire_all()
    assert db.get(models.Thing, later["id"]) is None


def test_purge_runs_at_start(client, admin_headers, db, now, monkeypatch):
    from app import database, database_setup, main, models

    # The test database already has its tables; only the purge is under test
    monkeypatch.setattr(database_setup, "setup", lambda engine: None)

    thing = create_thing(client, admin_headers, name="Alt")
    _delete(client, admin_headers, f"/api/things/{thing['id']}")
    db.get(models.Thing, thing["id"]).deleted_at = now.at() - timedelta(days=40)
    db.commit()
    main.start(database.engine)
    db.expire_all()
    assert db.get(models.Thing, thing["id"]) is None


def test_deleting_twice_or_restoring_a_live_thing_is_not_found(client, admin_headers):
    thing = create_thing(client, admin_headers, name="Mixer")
    assert _post(client, admin_headers, f"/api/bin/things/{thing['id']}/restore").status_code == 404
    _delete(client, admin_headers, f"/api/things/{thing['id']}")
    assert _delete(client, admin_headers, f"/api/things/{thing['id']}").status_code == 404


def test_one_file_that_cannot_be_removed_does_not_stop_the_purge(client, admin_headers, db, now, monkeypatch):
    from app import bin as bin_rules, files, models

    things = [create_thing(client, admin_headers, name=n) for n in ("Eins", "Zwei")]
    photos = [upload(client, admin_headers, t["id"], "PHOTO") for t in things]
    for thing in things:
        _delete(client, admin_headers, f"/api/things/{thing['id']}")
    real = files.remove

    def stuck(attachment_id):
        if attachment_id == photos[0]["id"]:
            raise PermissionError("no")
        real(attachment_id)

    monkeypatch.setattr(files, "remove", stuck)
    assert bin_rules.purge(db, now.at() + timedelta(days=31)) == 4
    assert db.get(models.Thing, things[1]["id"]) is None
    assert not files.path(photos[1]["id"]).exists()


def test_a_failing_purge_never_breaks_home_or_start(client, admin_headers, db, monkeypatch):
    from app import bin as bin_rules, database, database_setup, main

    calls = []

    def broken(db, now):
        calls.append(now)
        raise RuntimeError("boom")

    monkeypatch.setattr(bin_rules, "purge", broken)
    # Due now (logging in may have run it already), so the page really meets the failing purge
    monkeypatch.setattr(bin_rules, "last_purge", None)
    assert client.get("/api/home", headers=admin_headers).status_code == 200
    assert len(calls) == 1
    monkeypatch.setattr(database_setup, "setup", lambda engine: None)
    monkeypatch.setattr(bin_rules, "last_purge", None)
    main.start(database.engine)
