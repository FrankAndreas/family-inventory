import fake_hub

ADMIN = "Admin"
# What a change made with the hub's cookie must carry (auth.CSRF_VALUE)
CSRF = {"X-Requested-With": "inventory"}
OUTSIDE = {"Cf-Connecting-Ip": "203.0.113.7"}


def bearer(token: str) -> dict:
    return {"Authorization": f"Bearer {token}"}


def login(client, name=ADMIN) -> dict:
    """The (fake) hub's login of a person it lists, as the app gets it."""
    headers = bearer(fake_hub.token(name))
    assert client.get("/api/me", headers=headers).status_code == 200
    return headers


def add_person(name, role="CHILD") -> dict:
    """A family member added in the (fake) hub with access to the inventory, logged in: their headers. The app's row
    for them appears with their first request (or the next refresh of the people)."""
    fake_hub.current.add(name, role)
    return bearer(fake_hub.token(name))


def remove_from_hub(name: str) -> None:
    """The hub no longer lists the person for the inventory; their data stays here, hidden."""
    fake_hub.current.remove_access(name)


def outside(name=ADMIN, **extra) -> dict:
    """A request through the Cloudflare tunnel, logged in with Cloudflare Access's token."""
    return {**OUTSIDE, "Cf-Access-Jwt-Assertion": fake_hub.cloudflare_token(name), **extra}


def create_thing(client, headers, **fields) -> dict:
    """A thing added through the API by the person behind `headers`: its JSON as the app answers it."""
    response = client.post("/api/things", json=fields, headers={**headers, **CSRF})
    assert response.status_code == 201, response.text
    return response.json()


def image_bytes(fmt="JPEG", size=(40, 20), **save) -> bytes:
    """A small invented picture made with Pillow (no real photos in the repo)."""
    import io

    from PIL import Image

    out = io.BytesIO()
    Image.new("RGB", size, (200, 30, 30)).save(out, fmt, **save)
    return out.getvalue()


# The smallest file a PDF viewer accepts as one (an empty page); invented, like everything here
PDF = (
    b"%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n"
    b"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n"
)


def upload(client, headers, thing_id, kind, pdf=False) -> dict:
    """A file attached through the API (a small PDF, or else a small JPEG): its JSON as the app answers it."""
    if pdf:
        name, data, content_type = "beleg.pdf", PDF, "application/pdf"
    else:
        name, data, content_type = "foto.jpg", image_bytes(), "image/jpeg"
    response = client.post(
        f"/api/things/{thing_id}/attachments",
        files={"file": (name, data, content_type)},
        data={"kind": kind},
        headers={**headers, **CSRF},
    )
    assert response.status_code == 201, response.text
    return response.json()
