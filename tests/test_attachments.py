"""Photos, manuals, receipts and warranties attached to things (spec "Who sees what", Review Focus 1, 2 and 5). Every
picture and file here is made up in the test (Pillow), no real photos or receipts."""

import io
import struct
import zlib

from PIL import Image

from app import config
from helpers import CSRF, PDF, add_person, create_thing, image_bytes, login, outside, upload


def _id(client, headers) -> int:
    return client.get("/api/me", headers=headers).json()["id"]


def _send(client, headers, thing_id, name, data, content_type="application/octet-stream", kind="PHOTO"):
    return client.post(
        f"/api/things/{thing_id}/attachments",
        files={"file": (name, data, content_type)},
        data={"kind": kind},
        headers={**headers, **CSRF},
    )


def _refused(response, status, code):
    assert response.status_code == status, response.text
    assert response.json()["detail"] == code


def _image(response) -> Image.Image:
    assert response.status_code == 200, response.text
    return Image.open(io.BytesIO(response.content))


def _thing(client, headers, thing) -> dict:
    return client.get(f"/api/things/{thing['id']}", headers=headers).json()


def _patch_kind(client, headers, attachment, kind):
    return client.patch(f"/api/attachments/{attachment['id']}", json={"kind": kind}, headers={**headers, **CSRF})


def _set_cover(client, headers, thing, cover_id):
    return client.patch(f"/api/things/{thing['id']}", json={"cover_id": cover_id}, headers={**headers, **CSRF})


def _png_header(width: int, height: int) -> bytes:
    """A PNG that claims to be width × height: a small file that would unpack into a giant picture."""

    def chunk(kind: bytes, body: bytes) -> bytes:
        return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body))

    header = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    pixels = chunk(b"IDAT", zlib.compress(b"\0" * 64))
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header) + pixels + chunk(b"IEND", b"")


# --- What is stored -----------------------------------------------------------------------------------------------


def test_rotated_phone_photo_stored_upright_without_metadata(client):
    a = login(client)
    thing = create_thing(client, a, name="Velo")
    exif = Image.Exif()
    exif[0x0112] = 6  # Orientation: the camera was turned; shown turned by 90°
    exif[0x010F] = "Beispiel-Kamera"  # Make: metadata that must not be kept
    sent = _send(client, a, thing["id"], "IMG_0001.jpg", image_bytes(size=(40, 20), exif=exif), "image/jpeg")
    assert sent.status_code == 201, sent.text
    body = sent.json()
    assert body["kind"] == "PHOTO" and body["content_type"] == "image/jpeg" and body["has_thumbnail"] is True
    assert body["filename"] == "IMG_0001.jpg" and body["uploaded_by"] == _id(client, a)
    stored = _image(client.get(f"/api/attachments/{body['id']}", headers=a))
    assert stored.format == "JPEG" and stored.size == (20, 40)
    assert not stored.getexif() and "exif" not in stored.info
    assert body["size"] == len(client.get(f"/api/attachments/{body['id']}", headers=a).content)


def test_png_becomes_jpeg_with_thumbnail(client):
    a = login(client)
    thing = create_thing(client, a, name="Lampe")
    body = _send(client, a, thing["id"], "lampe.png", image_bytes("PNG", size=(3200, 1000)), "image/png").json()
    assert body["content_type"] == "image/jpeg" and body["filename"] == "lampe.jpg"
    assert _image(client.get(f"/api/attachments/{body['id']}", headers=a)).size == (1600, 500)
    thumb = _image(client.get(f"/api/attachments/{body['id']}/thumbnail", headers=a))
    assert thumb.format == "JPEG" and thumb.size == (320, 100)
    # Stored under the id only, never under the uploaded name
    assert (config.data_dir() / "files" / body["id"]).is_file()
    assert (config.data_dir() / "thumbs" / f"{body['id']}.jpg").is_file()


def test_heic_and_webp_become_jpeg(client):
    import pillow_heif

    pillow_heif.register_heif_opener()
    a = login(client)
    thing = create_thing(client, a, name="Kamera")
    for name, fmt in (("bild.heic", "HEIF"), ("bild.webp", "WEBP")):
        body = _send(client, a, thing["id"], name, image_bytes(fmt, size=(64, 32))).json()
        assert body["content_type"] == "image/jpeg" and body["has_thumbnail"] is True, name
        assert _image(client.get(f"/api/attachments/{body['id']}", headers=a)).size == (64, 32)


def test_pdf_kept_as_it_is_without_thumbnail(client):
    a = login(client)
    thing = create_thing(client, a, name="Waschmaschine")
    body = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    assert body["content_type"] == "application/pdf" and body["has_thumbnail"] is False and body["size"] == len(PDF)
    got = client.get(f"/api/attachments/{body['id']}", headers=a)
    assert got.status_code == 200 and got.content == PDF and got.headers["content-type"] == "application/pdf"
    _refused(client.get(f"/api/attachments/{body['id']}/thumbnail", headers=a), 404, "attachment_not_found")


def test_unreadable_files_refused(client):
    a = login(client)
    thing = create_thing(client, a, name="Drucker")
    _refused(_send(client, a, thing["id"], "notiz.txt", b"nur Text", "text/plain"), 400, "file_unreadable")
    # Claims to be a PDF, isn't one
    _refused(_send(client, a, thing["id"], "x.pdf", b"nur Text", "application/pdf"), 400, "file_unreadable")
    # A picture cut off on copying
    cut = image_bytes(size=(200, 200))[:300]
    _refused(_send(client, a, thing["id"], "kaputt.jpg", cut, "image/jpeg"), 400, "file_unreadable")
    # A picture format that isn't a photo's (GIF)
    _refused(_send(client, a, thing["id"], "anim.gif", image_bytes("GIF"), "image/gif"), 400, "file_unreadable")
    assert _thing(client, a, thing)["attachments"] == []


def test_decompression_bomb_refused(client):
    a = login(client)
    thing = create_thing(client, a, name="Poster")
    bomb = _png_header(20_000, 20_000)
    assert len(bomb) < 1000
    _refused(_send(client, a, thing["id"], "bombe.png", bomb, "image/png"), 400, "file_unreadable")


def test_file_over_25_mb_refused(client):
    a = login(client)
    thing = create_thing(client, a, name="Fernseher")
    big = PDF + b"\0" * (26 * 1024 * 1024)
    _refused(_send(client, a, thing["id"], "gross.pdf", big, "application/pdf", "MANUAL"), 413, "file_too_large")
    assert _thing(client, a, thing)["attachments"] == []
    assert not (config.data_dir() / "files").exists() or not any((config.data_dir() / "files").iterdir())


def test_file_headers_and_shown_name(client):
    a = login(client)
    thing = create_thing(client, a, name="Herd")
    sent = _send(client, a, thing["id"], '..\\..\\Anleitung "Herd"\r\n.pdf', PDF, "application/pdf", "MANUAL")
    body = sent.json()
    assert "\\" not in body["filename"] and "/" not in body["filename"] and "\r" not in body["filename"]
    assert body["filename"].endswith(".pdf")
    got = client.get(f"/api/attachments/{body['id']}", headers=a)
    disposition = got.headers["content-disposition"]
    assert disposition.startswith("inline;") and "\r" not in disposition and "\n" not in disposition
    assert got.headers["cache-control"] == "private"
    assert got.headers["x-content-type-options"] == "nosniff"
    plain = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    assert client.get(f"/api/attachments/{plain['id']}", headers=a).headers["content-disposition"] == (
        'inline; filename="beleg.pdf"'
    )


def test_unknown_kind_and_attachment(client):
    a = login(client)
    thing = create_thing(client, a, name="Tisch")
    assert _send(client, a, thing["id"], "x.pdf", PDF, kind="FOTO").status_code == 422
    _refused(client.get("/api/attachments/nope", headers=a), 404, "attachment_not_found")
    _refused(client.get("/api/attachments/nope/thumbnail", headers=a), 404, "attachment_not_found")
    _refused(_patch_kind(client, a, {"id": "nope"}, "MANUAL"), 404, "attachment_not_found")


# --- Who may upload -----------------------------------------------------------------------------------------------


def test_upload_needs_the_right_to_change(client):
    a, c = login(client), add_person("Kim")
    b = add_person("Robin", "PARENT")
    kim_id = _id(client, c)
    household = create_thing(client, a, name="Waschmaschine", visibility="ALL")
    _refused(_send(client, c, household["id"], "x.pdf", PDF, kind="MANUAL"), 403, "parents_only")
    hidden = create_thing(client, b, name="Geschenk", owner_id=_id(client, b), visibility="ONLY_ME")
    _refused(_send(client, a, hidden["id"], "x.pdf", PDF, kind="MANUAL"), 404, "thing_not_found")
    # A child on their own thing, also one a parent added, and also a receipt
    own = create_thing(client, a, name="Lego", owner_id=kim_id)
    assert upload(client, c, own["id"], kind="RECEIPT", pdf=True)["uploaded_by"] == kim_id


def test_receipt_from_outside_refused(client):
    a = login(client)
    thing = create_thing(client, a, name="TV")
    for kind in ("RECEIPT", "WARRANTY"):
        _refused(_send(client, outside(), thing["id"], "b.pdf", PDF, kind=kind), 403, "not_from_outside")
    # Photos and manuals are fine from outside
    assert upload(client, outside(), thing["id"], kind="PHOTO")["kind"] == "PHOTO"
    assert len(_thing(client, a, thing)["attachments"]) == 1


# --- Who sees what (Review Focus 1, 2) ----------------------------------------------------------------------------


def test_receipt_url_from_outside_is_404_even_when_public(client):
    a = login(client)
    thing = create_thing(client, a, name="TV", visibility="ALL", price_public=True)
    receipt = upload(client, a, thing["id"], kind="RECEIPT", pdf=True)
    assert client.get(f"/api/attachments/{receipt['id']}", headers=outside()).status_code == 404
    assert client.get(f"/api/attachments/{receipt['id']}", headers=a).status_code == 200


def test_outside_thing_leaves_receipts_out(client):
    a = login(client)
    thing = create_thing(client, a, name="TV", visibility="ALL", price_public=True)
    receipt = upload(client, a, thing["id"], kind="RECEIPT", pdf=True)
    warranty = upload(client, a, thing["id"], kind="WARRANTY", pdf=True)
    photo = upload(client, a, thing["id"], kind="PHOTO")
    seen = _thing(client, outside(), thing)
    assert [x["id"] for x in seen["attachments"]] == [photo["id"]]
    # Left out, not even counted from outside
    assert seen["receipts_hidden"] == 0
    for hidden in (receipt, warranty):
        _refused(client.get(f"/api/attachments/{hidden['id']}", headers=outside()), 404, "attachment_not_found")
        _refused(_patch_kind(client, outside(**CSRF), hidden, "OTHER"), 404, "attachment_not_found")
    assert client.get(f"/api/attachments/{photo['id']}", headers=outside()).status_code == 200
    home = _thing(client, a, thing)
    assert {x["id"] for x in home["attachments"]} == {receipt["id"], warranty["id"], photo["id"]}
    assert home["receipts_hidden"] == 0


def test_hidden_things_files_are_404(client):
    a, b = login(client), add_person("Robin", "PARENT")
    thing = create_thing(client, b, name="Geschenk", owner_id=_id(client, b), visibility="ONLY_ME")
    photo = upload(client, b, thing["id"], kind="PHOTO")
    assert client.get(f"/api/attachments/{photo['id']}/thumbnail", headers=b).status_code == 200
    for url in (f"/api/attachments/{photo['id']}", f"/api/attachments/{photo['id']}/thumbnail"):
        _refused(client.get(url, headers=a), 404, "attachment_not_found")
    _refused(_patch_kind(client, a, photo, "OTHER"), 404, "attachment_not_found")


def test_child_sees_own_receipt_not_gift_receipt(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Velo", owner_id=_id(client, c), visibility="ALL")
    gift = upload(client, a, thing["id"], kind="RECEIPT", pdf=True)
    _refused(client.get(f"/api/attachments/{gift['id']}", headers=c), 404, "attachment_not_found")
    seen = _thing(client, c, thing)
    assert seen["attachments"] == [] and seen["receipts_hidden"] == 1
    own = upload(client, c, thing["id"], kind="RECEIPT", pdf=True)
    assert client.get(f"/api/attachments/{own['id']}", headers=c).status_code == 200
    seen = _thing(client, c, thing)
    assert [x["id"] for x in seen["attachments"]] == [own["id"]] and seen["receipts_hidden"] == 1
    # A child can't change a receipt it doesn't see (Review Focus 3): it stays as it was
    _refused(_patch_kind(client, c, gift, "PHOTO"), 404, "attachment_not_found")


def test_switch_shows_receipts_to_the_family(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Sofa", visibility="ALL")
    receipt = upload(client, a, thing["id"], kind="WARRANTY", pdf=True)
    manual = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    assert [x["id"] for x in _thing(client, c, thing)["attachments"]] == [manual["id"]]
    client.patch(f"/api/things/{thing['id']}", json={"price_public": True}, headers={**a, **CSRF})
    seen = _thing(client, c, thing)
    assert [x["id"] for x in seen["attachments"]] == [receipt["id"], manual["id"]] and seen["receipts_hidden"] == 0
    assert client.get(f"/api/attachments/{receipt['id']}", headers=c).status_code == 200


# --- Changing the kind and the cover ------------------------------------------------------------------------------


def test_change_kind(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Waschmaschine")
    manual = upload(client, a, thing["id"], kind="OTHER", pdf=True)
    changed = _patch_kind(client, a, manual, "MANUAL")
    assert changed.status_code == 200 and changed.json()["kind"] == "MANUAL"
    # A child sees the household's manual, but doesn't change it
    _refused(_patch_kind(client, c, manual, "OTHER"), 403, "parents_only")
    # From outside, nothing becomes a receipt
    _refused(_patch_kind(client, outside(**CSRF), manual, "RECEIPT"), 403, "not_from_outside")
    wrong = client.patch(f"/api/attachments/{manual['id']}", json={"kind": "NOPE"}, headers={**a, **CSRF})
    assert wrong.status_code == 422
    assert [x["kind"] for x in _thing(client, a, thing)["attachments"]] == ["MANUAL"]


def test_cover_must_be_a_photo_of_the_thing(client):
    a = login(client)
    thing = create_thing(client, a, name="Velo")
    other = create_thing(client, a, name="Auto")
    photo = upload(client, a, thing["id"], kind="PHOTO")
    manual = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    elsewhere = upload(client, a, other["id"], kind="PHOTO")
    for wrong in (manual["id"], elsewhere["id"], "nope"):
        _refused(_set_cover(client, a, thing, wrong), 400, "cover_not_a_photo")
    refused = client.post("/api/things", json={"name": "Neu", "cover_id": photo["id"]}, headers={**a, **CSRF})
    _refused(refused, 400, "cover_not_a_photo")
    assert _set_cover(client, a, thing, photo["id"]).json()["cover_id"] == photo["id"]
    # No longer a photo: no longer the cover
    _patch_kind(client, a, photo, "OTHER")
    assert _thing(client, a, thing)["cover_id"] is None
    _patch_kind(client, a, photo, "PHOTO")
    _set_cover(client, a, thing, photo["id"])
    assert _set_cover(client, a, thing, None).json()["cover_id"] is None


def test_a_pdf_is_never_a_photo(client):
    a = login(client)
    thing = create_thing(client, a, name="Kühlschrank")
    _refused(_send(client, a, thing["id"], "anleitung.pdf", PDF, "application/pdf", "PHOTO"), 400, "photo_not_an_image")
    assert _thing(client, a, thing)["attachments"] == []
    assert not (config.data_dir() / "files").exists() or not any((config.data_dir() / "files").iterdir())
    manual = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    _refused(_patch_kind(client, a, manual, "PHOTO"), 400, "photo_not_an_image")
    _refused(_set_cover(client, a, thing, manual["id"]), 400, "cover_not_a_photo")
    assert [x["kind"] for x in _thing(client, a, thing)["attachments"]] == ["MANUAL"]


def test_cover_without_a_thumbnail_is_refused(client, db):
    """A PDF stored as a photo before photos had to be pictures still can't become the cover."""
    from app import models

    a = login(client)
    thing = create_thing(client, a, name="Ofen")
    manual = upload(client, a, thing["id"], kind="MANUAL", pdf=True)
    db.get(models.Attachment, manual["id"]).kind = models.AttachmentKind.PHOTO
    db.commit()
    _refused(_set_cover(client, a, thing, manual["id"]), 400, "cover_not_a_photo")


def test_shown_name_is_cleaned():
    """The browser's name is only shown: no folders, no control characters (the test client escapes those, so they
    are checked here directly), ".jpg" for what is stored as a JPEG, at most 200 characters."""
    from app.attachments import shown_name

    assert shown_name('C:\\Users\\x\\Anleitung "Herd"\r\n.pdf', "application/pdf") == 'Anleitung "Herd".pdf'
    assert shown_name("../../etc/passwd", "application/pdf") == "passwd.pdf"
    assert shown_name("rechnung\u202efdp.exe", "application/pdf") == "rechnungfdp.pdf"
    assert shown_name("IMG_0001.HEIC", "image/jpeg") == "IMG_0001.jpg"
    assert shown_name("", "image/jpeg") == "datei.jpg" and shown_name("..", "application/pdf") == "datei.pdf"
    assert shown_name(".bashrc", "application/pdf") == ".bashrc.pdf"
    assert shown_name("anleitung.exe", "application/pdf") == "anleitung.pdf"
    assert shown_name("Anleitung", "application/pdf") == "Anleitung.pdf"
    assert shown_name("Anleitung.PDF", "application/pdf") == "Anleitung.PDF"
    assert len(shown_name("x" * 300 + ".pdf", "application/pdf")) == 200
    assert shown_name("x" * 300 + ".pdf", "application/pdf").endswith(".pdf")


def test_child_cant_turn_a_parents_receipt_into_an_ordinary_file(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Velo", owner_id=_id(client, c), visibility="ALL", price_public=True)
    receipt = upload(client, a, thing["id"], kind="RECEIPT", pdf=True)
    warranty = upload(client, a, thing["id"], kind="WARRANTY", pdf=True)
    # The child sees them through the switch, and may change the thing, but not make them ordinary files
    for hidden in (receipt, warranty):
        assert client.get(f"/api/attachments/{hidden['id']}", headers=c).status_code == 200
        for kind in ("OTHER", "PHOTO", "MANUAL"):
            _refused(_patch_kind(client, c, hidden, kind), 403, "parents_only")
    # Between the receipt kinds is fine: still a receipt
    assert _patch_kind(client, c, receipt, "WARRANTY").json()["kind"] == "WARRANTY"
    _patch_kind(client, c, receipt, "RECEIPT")
    client.patch(f"/api/things/{thing['id']}", json={"price_public": False}, headers={**a, **CSRF})
    _refused(client.get(f"/api/attachments/{receipt['id']}", headers=c), 404, "attachment_not_found")
    # From outside it stays not found, also as an attempt to change it
    _refused(_patch_kind(client, outside(**CSRF), receipt, "OTHER"), 404, "attachment_not_found")
    _refused(client.get(f"/api/attachments/{receipt['id']}", headers=outside()), 404, "attachment_not_found")
    assert [x["kind"] for x in _thing(client, a, thing)["attachments"]] == ["RECEIPT", "WARRANTY"]


def test_uploader_and_parents_may_turn_a_receipt_into_a_file(client):
    a, c = login(client), add_person("Kim")
    thing = create_thing(client, a, name="Lego", owner_id=_id(client, c))
    own = upload(client, c, thing["id"], kind="RECEIPT", pdf=True)
    assert _patch_kind(client, c, own, "MANUAL").json()["kind"] == "MANUAL"
    parents = upload(client, a, thing["id"], kind="WARRANTY", pdf=True)
    assert _patch_kind(client, a, parents, "OTHER").json()["kind"] == "OTHER"
