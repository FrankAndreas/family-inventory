"""The contract check's API session (scripts/contract-check.sh starts the hub, the stand-in budget and both backends,
then runs this, a mode at a time):

  session    sets up invented people in the fresh hub, runs the same session against each backend and compares the
             answers; then reads everything each backend has, as everyone, and keeps that for the next mode
  swapped    each backend runs on the other's data: everything is read again and must be, to the byte, what the data's
             author answered
  no-budget  the budget is switched off
  no-hub     the hub is stopped; then checks that all modes together covered every route and every error code

Compared are the status, all headers but IGNORED_HEADERS and the body. Between two sessions ids are numbered in the order
they appear, times are reduced to their shape (and a thing's updated_at to whether it moved), ETag and Last-Modified to
being there, pictures are compared by type, size (± 1 px) and the colours of their corners, request validation (422) by
status, the `Value error, <code>` codes and the places (loc). What that leaves out is checked on each side by itself
(faults): a time lies within the session, in UTC, and an attachment's size is its file's. The answers that differ on
purpose are listed in ALLOWED, each for one step only.
Run by the repository's venv (Pillow makes the pictures), from a folder of its own: --state.
"""

import argparse
import hashlib
import io
import json
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass
from datetime import date, datetime, timedelta, timezone
from email.utils import parsedate_to_datetime
from pathlib import Path

import pillow_heif
from PIL import Image

pillow_heif.register_heif_opener()

DIFFERENT = 3  # the exit status when answers differ; 1 is Python's for a crash
ROOT = Path(__file__).resolve().parent.parent
ADMIN_PIN = "1111"
PIN = "2468"
HUB_HEADERS = {"X-Requested-With": "hub"}
CSRF = {"X-Requested-With": "inventory"}
OUTSIDE_IP = {"Cf-Connecting-Ip": "203.0.113.7"}
OUTSIDE = " outside"
# Parents: Pat and Sam; children: Kim, Lou and Rolf (who leaves the hub during the session); Noa has no access.
# Pat and Kim also come from outside, through the (stand-in) Cloudflare Access
PEOPLE = {"Pat": "PARENT", "Kim": "CHILD", "Sam": "PARENT", "Lou": "CHILD", "Rolf": "CHILD", "Noa": "PARENT"}
FROM_OUTSIDE = ("Pat", "Kim")
READERS = ("Pat", "Sam", "Kim", "Lou", "Pat" + OUTSIDE, "Kim" + OUTSIDE)

# Of the connection and the server's name, not of the answer
IGNORED_HEADERS = {"date", "server", "connection", "transfer-encoding"}
UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
TIME = re.compile(r"^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?$")
PDF = (
    b"%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n"
    b"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R/Size 4>>\n%%EOF\n"
)


# --- requests ----------------------------------------------------------------------------------------------------


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


OPENER = urllib.request.build_opener(NoRedirect())


def request(method, url, body=None, headers=None, content_type="application/json"):
    """(status, headers, body bytes); never raises on an HTTP status."""
    data = None
    headers = dict(headers or {})
    if body is not None:
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
        headers["Content-Type"] = content_type
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        with OPENER.open(req, timeout=60) as resp:
            return resp.status, resp.headers, resp.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers, e.read()


def multipart(fields, file=None):
    """The body of a form and its content type; file: (name, bytes, type), sent before the fields as the page does."""
    boundary = uuid.uuid4().hex
    parts = []
    if file is not None:
        name, data, mime = file
        parts.append(
            f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\n'
            f"Content-Type: {mime}\r\n\r\n".encode() + data + b"\r\n"
        )
    for name, value in fields.items():
        parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"\r\n\r\n{value}\r\n'.encode())
    parts.append(f"--{boundary}--\r\n".encode())
    return b"".join(parts), f"multipart/form-data; boundary={boundary}"


# --- the hub: people and their logins --------------------------------------------------------------------------


class Hub:
    def __init__(self, url, state):
        self.url, self.state = url, state

    def login(self, name, pin=PIN):
        """The person's hub_session token and the cookies the hub needs for changes."""
        status, headers, body = request("POST", f"{self.url}/api/login", {"name": name, "pin": pin}, HUB_HEADERS)
        if status != 200:
            sys.exit(f"hub login of {name}: {status} {body[:200]!r}")
        cookies = [c.split(";")[0] for c in headers.get_all("Set-Cookie") or []]
        session = next(c for c in cookies if c.startswith("hub_session="))
        return session.split("=", 1)[1], "; ".join(c for c in cookies if c.startswith(("hub_session=", "hub_manage=")))

    def as_admin(self, method, path, body=None):
        _, cookies = self.login("Admin", ADMIN_PIN)
        status, _, answer = request(method, f"{self.url}{path}", body, {**HUB_HEADERS, "Cookie": cookies})
        if status >= 300:
            sys.exit(f"hub {method} {path}: {status} {answer[:200]!r}")
        return json.loads(answer)

    def set_up(self):
        """The people and the inventory's tile; returns everyone's tokens ("Pat", "Pat outside", ...)."""
        self.ids = {
            name: self.as_admin("POST", "/api/people", {
                "name": name, "pin": PIN, "role": role,
                "email": f"{name.lower()}@example.org" if name in FROM_OUTSIDE else None,
            })["id"]
            for name, role in PEOPLE.items()
        }
        self.tile = self.as_admin("POST", "/api/tiles", {
            "name": "Inventar", "local_url": "http://localhost", "app_key": "inventory", "people": self.with_access(),
        })["id"]
        # An address counts once its mailed link was opened
        self.wait_for_mails(len(FROM_OUTSIDE))
        for line in (self.state / "outbox.jsonl").read_text().splitlines():
            token = re.search(r"#(?:token=)?([\w-]{20,})", json.loads(line)["text"]).group(1)
            status, _, answer = request("POST", f"{self.url}/api/email-confirm", {"token": token}, HUB_HEADERS)
            if status >= 300:
                sys.exit(f"hub email-confirm: {status} {answer[:200]!r}")
        tokens = {name: self.login(name)[0] for name in PEOPLE}
        # Signed by the hub's stand-in for Cloudflare Access (contract-check.sh)
        signed = json.loads((self.state / "cloudflare-tokens.json").read_text())
        return tokens | {name + OUTSIDE: signed[f"{name.lower()}@example.org"] for name in FROM_OUTSIDE} | {
            "Stranger" + OUTSIDE: signed["stranger@example.org"]
        }

    def wait_for_mails(self, count):
        outbox = self.state / "outbox.jsonl"
        for _ in range(50):
            if outbox.exists() and len(outbox.read_text().splitlines()) >= count:
                return
            time.sleep(0.1)
        sys.exit("the hub's mails did not arrive")

    def with_access(self):
        return [i for name, i in self.ids.items() if name != "Noa"]

    def give_access(self, people):
        self.as_admin("PATCH", f"/api/tiles/{self.tile}", {"people": people})


# --- pictures ----------------------------------------------------------------------------------------------------

CORNERS = ((200, 30, 30), (30, 160, 60), (30, 60, 200), (220, 200, 40))


def picture(width, height, file_format, **save):
    """An invented picture: four areas of one colour each, so a turned or wrongly coloured one is noticed."""
    image = Image.new("RGB", (width, height))
    for i, colour in enumerate(CORNERS):
        x, y = (i % 2) * (width // 2), (i // 2) * (height // 2)
        image.paste(colour, (x, y, width if i % 2 else width // 2, height if i // 2 else height // 2))
    return encoded(image, file_format, **save)


def encoded(image, file_format, **save):
    out = io.BytesIO()
    image.save(out, file_format, **save)
    return out.getvalue()


def rotated_jpeg(width, height):
    """A phone's photo: stored lying, its EXIF says to turn it."""
    exif = Image.Exif()
    exif[0x0112] = 6
    return picture(width, height, "JPEG", exif=exif)


def look_of(data):
    """What is compared of a picture: its format, size and corner colours."""
    with Image.open(io.BytesIO(data)) as image:
        w, h = image.size
        rgb = image.convert("RGB")
        spots = ((w // 8, h // 8), (w - 1 - w // 8, h // 8), (w // 8, h - 1 - h // 8), (w - 1 - w // 8, h - 1 - h // 8))
        return {
            "format": image.format, "size": [w, h], "corners": [list(rgb.getpixel(spot)) for spot in spots],
            "metadata": bool(image.getexif()),
        }


# --- the session -------------------------------------------------------------------------------------------------


def utc_now():
    return datetime.now(timezone.utc).replace(tzinfo=None)


def parts(value):
    """Every dict in an answer's body."""
    if isinstance(value, dict):
        yield value
    for inner in value.values() if isinstance(value, dict) else value if isinstance(value, list) else ():
        yield from parts(inner)


class Session:
    """One backend's run: every answer recorded under its step's name. With `fresh` (all data is this session's own) also
    what `faults` needs: when the session began and the answer came, and the length of each attachment's file, read as
    soon as the attachment is first answered."""

    def __init__(self, base, tokens, fresh=False):
        self.base, self.tokens, self.fresh = base, tokens, fresh
        self.began, self.lengths = utc_now(), {}
        self.records = []

    def call(self, step, who, method, path, body=None, headers=None, content_type="application/json"):
        sent = {}
        if who and who.endswith(OUTSIDE):
            sent = OUTSIDE_IP | {"Cf-Access-Jwt-Assertion": self.tokens[who]} | CSRF
        elif who:
            sent = {"Authorization": f"Bearer {self.tokens[who]}"}
        status, answer_headers, answer = request(
            method, f"{self.base}{path}", body, sent | (headers or {}), content_type
        )
        record = {
            "step": step, "method": method, "path": urllib.parse.urlsplit(path).path, "status": status,
            "headers": {k.lower(): v for k, v in answer_headers.items() if k.lower() not in IGNORED_HEADERS},
            "sha256": hashlib.sha256(answer).hexdigest(),
        }
        kind = answer_headers.get("Content-Type") or ""
        if kind.startswith("image/") and status == 200:
            record["picture"] = look_of(answer)
        elif kind.startswith("application/json") and answer:
            record["body"] = json.loads(answer)
            # JSON may be written with other spaces: its content is compared instead
            del record["sha256"]
            record["headers"].pop("content-length", None)
        else:
            record["body"] = answer.decode("latin-1")
        if self.fresh:
            record["between"] = [self.began.isoformat(), utc_now().isoformat()]
            for part in parts(record.get("body")):
                if "content_type" in part and "size" in part and part["id"] not in self.lengths:
                    got, _, file = request("GET", f"{self.base}/api/attachments/{part['id']}", headers=sent)
                    self.lengths[part["id"]] = len(file) if got == 200 else f"none, but {got}"
            record["lengths"] = dict(self.lengths)
        self.records.append(record)
        return record.get("body")

    def etag_of(self, step):
        return next(r for r in self.records if r["step"] == step)["headers"].get("etag", "")

    def upload(self, step, who, thing, kind, name, data, mime, **more):
        fields = {} if kind is None else {"kind": kind}
        body, content_type = multipart(fields, None if data is None else (name, data, mime))
        return self.call(step, who, "POST", f"/api/things/{thing['id']}/attachments", body, content_type=content_type,
                         **more)

    def files_of(self, step, who, attachment):
        self.call(f"{step}: file", who, "GET", f"/api/attachments/{attachment['id']}")
        self.call(f"{step}: thumbnail", who, "GET", f"/api/attachments/{attachment['id']}/thumbnail")


ABSENT = "00000000-0000-4000-8000-000000000000"


def run(base, tokens, hub):
    s = Session(base, tokens, fresh=True)
    today = date.today()

    def day(offset):
        return (today + timedelta(days=offset)).isoformat()

    # Logins
    s.call("health", None, "GET", "/health")
    s.call("config", None, "GET", "/api/config")
    s.call("config outside", None, "GET", "/api/config", headers=OUTSIDE_IP)
    s.call("no login", None, "GET", "/api/me")
    s.call("bad login", None, "GET", "/api/me", headers={"Authorization": "Bearer not-a-hub-token"})
    s.call("no access", "Noa", "GET", "/api/me")
    s.call("no login outside", None, "GET", "/api/me", headers=OUTSIDE_IP)
    s.call("home cookie outside", None, "GET", "/api/me", headers=OUTSIDE_IP | {"Cookie": f"hub_session={tokens['Pat']}"})
    s.call("stranger outside", "Stranger" + OUTSIDE, "GET", "/api/me")
    s.call("cookie login", None, "GET", "/api/me", headers={"Cookie": f"hub_session={tokens['Pat']}"})
    for who in READERS:
        s.call(f"me {who}", who, "GET", "/api/me")
    s.call("users outside", "Pat" + OUTSIDE, "GET", "/api/users")
    ids = {u["name"]: u["id"] for u in s.call("users", "Pat", "GET", "/api/users")}
    cookie = {"Cookie": f"hub_session={tokens['Pat']}"}
    s.call("csrf", None, "POST", "/api/things", {"name": "Lampe"}, headers=cookie)
    s.call("csrf outside", "Pat" + OUTSIDE, "POST", "/api/things", {"name": "Lampe"}, headers={"X-Requested-With": "x"})
    s.call("home, nothing there", "Pat", "GET", "/api/home")

    # Adding things: all three visibilities, every field, and what is refused
    washer = s.call("create full", "Pat", "POST", "/api/things", {
        "name": "  Waschmaschine  ", "manufacturer": "Beispiel", "model": "WM 100", "shop": "Müsterli AG",
        "location": "Keller", "notes": "Läuft <leise> & gut\n", "purchase_date": "2026-01-31", "price_cents": 89900,
        "warranty_until": day(30), "fields": [{"label": " Seriennummer ", "value": " SN-0042 "}, {"label": "Farbe", "value": ""}],
    })
    lamp = s.call("create minimal", None, "POST", "/api/things", {"name": "Lampe"}, headers=cookie | CSRF)
    ring = s.call("create parents", "Pat", "POST", "/api/things", {
        "name": "Ring", "visibility": "PARENTS", "price_cents": 45000, "warranty_until": day(0)})
    diary = s.call("create only me", "Pat", "POST", "/api/things", {
        "name": "Tagebuch", "visibility": "ONLY_ME", "owner_id": ids["Pat"]})
    gift = s.call("create gift", "Pat", "POST", "/api/things", {
        "name": "Älplerhorn", "owner_id": ids["Kim"], "price_cents": 12000, "warranty_until": day(61)})
    bike = s.call("create by child", "Kim", "POST", "/api/things", {
        "name": "velo", "owner_id": ids["Kim"], "price_cents": 5000, "price_public": False, "warranty_until": day(60)})
    secret = s.call("create only me by child", "Kim", "POST", "/api/things", {
        "name": "Schatzkiste", "owner_id": ids["Kim"], "visibility": "ONLY_ME"})
    kept = s.call("create child's, parents", "Pat", "POST", "/api/things", {
        "name": "Zelt", "owner_id": ids["Kim"], "visibility": "PARENTS", "warranty_until": day(-1)})
    rolfs = s.call("create by Rolf", "Rolf", "POST", "/api/things", {
        "name": "Uhr", "owner_id": ids["Rolf"], "visibility": "ONLY_ME"})
    outside = s.call("create outside", "Pat" + OUTSIDE, "POST", "/api/things", {"name": "Koffer"})
    for step, who, sent in (
        ("household by child", "Kim", {"name": "x"}),
        ("another's by child", "Kim", {"name": "x", "owner_id": ids["Pat"]}),
        ("switch by child", "Kim", {"name": "x", "owner_id": ids["Kim"], "price_public": True}),
        ("price outside", "Pat" + OUTSIDE, {"name": "x", "price_cents": 1}),
        ("unknown owner", "Pat", {"name": "x", "owner_id": 99999}),
        ("private household", "Pat", {"name": "x", "visibility": "ONLY_ME"}),
        ("cover", "Pat", {"name": "x", "cover_id": ABSENT}),
        ("empty name", "Pat", {"name": "  "}),
        ("no name", "Pat", {}),
        ("null name", "Pat", {"name": None}),
        ("long name", "Pat", {"name": "x" * 201}),
        ("negative price", "Pat", {"name": "x", "price_cents": -1}),
        ("bad date", "Pat", {"name": "x", "purchase_date": "31.01.2026"}),
        ("bad visibility", "Pat", {"name": "x", "visibility": "SOME"}),
        ("unknown key", "Pat", {"name": "x", "budget_transaction_id": "t-velo"}),
        ("null fields", "Pat", {"name": "x", "fields": None}),
        ("empty label", "Pat", {"name": "x", "fields": [{"label": " ", "value": "y"}]}),
        ("51 fields", "Pat", {"name": "x", "fields": [{"label": "a", "value": "b"}] * 51}),
    ):
        s.call(f"create refused: {step}", who, "POST", "/api/things", sent)
    s.call("create refused: no JSON", "Pat", "POST", "/api/things", b"{not json")
    s.call("create refused: no body", "Pat", "POST", "/api/things")

    # Who sees what
    made = {"washer": washer, "lamp": lamp, "ring": ring, "diary": diary, "gift": gift, "bike": bike,
            "secret": secret, "kept": kept, "rolfs": rolfs, "outside": outside}
    for who in READERS:
        for name, thing in made.items():
            s.call(f"see {name} as {who}", who, "GET", f"/api/things/{thing['id']}")
        s.call(f"things {who}", who, "GET", "/api/things")
    s.call("absent thing", "Pat", "GET", f"/api/things/{ABSENT}")
    s.call("malformed id", "Pat", "GET", "/api/things/not-an-id")
    s.call("upper-case id", "Pat", "GET", f"/api/things/{lamp['id'].upper()}")

    # Changing
    def patch(step, who, thing, sent):
        return s.call(f"change: {step}", who, "PATCH", f"/api/things/{thing['id']}", sent)

    patch("some keys", "Pat", washer, {"model": None, "notes": "", "fields": [{"label": "Nr.", "value": "7"}]})
    patch("nothing", "Pat", washer, {})
    patch("by child", "Kim", washer, {"name": "x"})
    patch("hidden from child", "Kim", ring, {"name": "x"})
    patch("own by child", "Kim", bike, {"name": "Velo", "price_public": False})
    patch("gift by child", "Kim", gift, {"notes": "Danke!", "price_public": False})
    patch("gift's price by child", "Kim", gift, {"price_cents": 1})
    patch("switch by child", "Kim", bike, {"price_public": True})
    patch("owner by child", "Kim", bike, {"owner_id": ids["Lou"]})
    patch("switch by parent", "Sam", washer, {"price_public": True})
    s.call("see public price as Lou", "Lou", "GET", f"/api/things/{washer['id']}")
    s.call("see public price outside", "Kim" + OUTSIDE, "GET", f"/api/things/{washer['id']}")
    patch("outside", "Pat" + OUTSIDE, outside, {"location": "Estrich", "owner_id": ids["Sam"]})
    patch("price outside", "Pat" + OUTSIDE, washer, {"price_cents": 1})
    patch("switch outside", "Pat" + OUTSIDE, washer, {"price_public": True})
    patch("price away", "Pat", ring, {"price_cents": None})
    patch("private household", "Pat", lamp, {"visibility": "ONLY_ME"})
    patch("unknown owner", "Pat", lamp, {"owner_id": 99999})
    patch("null visibility", "Pat", lamp, {"visibility": None})
    patch("unknown key", "Pat", lamp, {"id": "x"})
    patch("absent", "Pat", {"id": ABSENT}, {"name": "x"})

    # Finding
    s.call("things Pat again", "Pat", "GET", "/api/things")
    for query in ("q=ALPLER", "q=horn%20al", "q=beispiel%20keller", "q=nichts", "q=", "owner=household", "owner=99999",
                  f"owner={ids['Kim']}", "warranty=running", "warranty=ended", "disposed=true", "disposed=perhaps",
                  "owner=", "warranty=", "disposed=", "budget_transaction=", "budget_asset="):
        s.call(f"things?{query}", "Pat", "GET", f"/api/things?{query}")
    for who in READERS:
        s.call(f"home {who}", who, "GET", "/api/home")

    # Files: every sort taken, and what is refused
    photo = s.upload("upload jpeg", "Pat", washer, "PHOTO", "küche.JPG", picture(1000, 600, "JPEG"), "image/jpeg")
    big = s.upload("upload 12 MP", "Pat", washer, "PHOTO", "gross.jpeg", picture(4000, 3000, "JPEG"), "image/jpeg")
    turned = s.upload("upload turned", "Pat", washer, "PHOTO", "IMG 1.jpg", rotated_jpeg(2500, 1111), "image/jpeg")
    png = s.upload("upload png", "Pat", washer, "OTHER", "plan.png", picture(333, 1700, "PNG"), "image/png")
    webp = s.upload("upload webp", "Kim", bike, "PHOTO", "velo", picture(900, 901, "WEBP", lossless=True), "image/webp")
    heic = s.upload("upload heic", "Kim", bike, "PHOTO", "IMG_2.HEIC", picture(1800, 1200, "HEIF"), "image/heic")
    glass = s.upload("upload transparent", "Pat", lamp, "OTHER", "glas.png",
                     encoded(Image.new("RGBA", (80, 40), (0, 0, 0, 0)), "PNG"), "image/png")
    manual = s.upload("upload pdf", "Pat", washer, "MANUAL", "C:\\Dokumente\\Anleitung \u201eneu\u201c.pdf", PDF,
                      "application/pdf")
    receipt = s.upload("upload receipt", "Pat", washer, "RECEIPT", "beleg", PDF, "application/octet-stream")
    warranty = s.upload("upload gift's warranty", "Pat", gift, "WARRANTY", "garantie.pdf", PDF, "application/pdf")
    own = s.upload("upload receipt by child", "Kim", bike, "RECEIPT", "quittung.pdf", PDF, "application/pdf")
    hidden = s.upload("upload hidden receipt", "Pat", bike, "RECEIPT", "geheim.pdf", PDF, "application/pdf")
    s.upload("upload outside", "Kim" + OUTSIDE, bike, "PHOTO", "unterwegs.jpg", picture(64, 48, "JPEG"), "image/jpeg")
    damaged = s.call("create for a damaged photo", "Pat", "POST", "/api/things", {"name": "Defekt"})
    s.upload("upload damaged exif", "Pat", damaged, "PHOTO", "x.jpg",
             (ROOT / "backend-go/internal/api/testdata/jpeg_broken_exif.jpg").read_bytes(), "image/jpeg")
    s.call("away with the damaged photo", "Pat", "DELETE", f"/api/things/{damaged['id']}")
    small = picture(40, 20, "JPEG")
    for step, who, thing, sent in (
        ("receipt outside", "Pat" + OUTSIDE, washer, ("RECEIPT", "b.pdf", PDF, "application/pdf")),
        ("by child", "Kim", washer, ("PHOTO", "x.jpg", small, "image/jpeg")),
        ("hidden thing", "Lou", ring, ("PHOTO", "x.jpg", small, "image/jpeg")),
        ("absent thing", "Pat", {"id": ABSENT}, ("PHOTO", "x.jpg", small, "image/jpeg")),
        ("pdf as photo", "Pat", washer, ("PHOTO", "x.pdf", PDF, "application/pdf")),
        ("text", "Pat", washer, ("OTHER", "notes.txt", b"just text", "text/plain")),
        ("no pdf", "Pat", washer, ("OTHER", "x.pdf", small, "application/pdf")),
        ("gif", "Pat", washer, ("PHOTO", "x.gif", encoded(Image.new("RGB", (9, 9)), "GIF"), "image/gif")),
        ("half a jpeg", "Pat", washer, ("PHOTO", "x.jpg", picture(900, 900, "JPEG")[:2000], "image/jpeg")),
        ("empty", "Pat", washer, ("OTHER", "x.jpg", b"", "image/jpeg")),
        ("too large", "Pat", washer, ("OTHER", "x.pdf", PDF + bytes(25 * 1024 * 1024), "application/pdf")),
        ("bad kind", "Pat", washer, ("NOTE", "x.jpg", small, "image/jpeg")),
        ("no kind", "Pat", washer, (None, "x.jpg", small, "image/jpeg")),
        ("no file", "Pat", washer, ("PHOTO", "", None, "")),
    ):
        s.upload(f"upload refused: {step}", who, thing, *sent)
    s.upload("upload refused: csrf", None, washer, "PHOTO", "x.jpg", small, "image/jpeg", headers=cookie)
    s.call("upload refused: no form", "Pat", "POST", f"/api/things/{washer['id']}/attachments", {"kind": "PHOTO"})

    files = {"photo": photo, "big": big, "turned": turned, "png": png, "webp": webp, "heic": heic, "glass": glass,
             "manual": manual, "receipt": receipt, "warranty": warranty, "own": own, "hidden": hidden}
    for who in READERS:
        for name, attachment in files.items():
            s.files_of(f"{name} as {who}", who, attachment)
        for name in ("washer", "bike", "gift"):
            s.call(f"see {name} with files as {who}", who, "GET", f"/api/things/{made[name]['id']}")
    s.files_of("absent", "Pat", {"id": ABSENT})
    s.files_of("malformed", "Pat", {"id": "not-an-id"})
    for wanted in ("bytes=0-9", "bytes=20-", "bytes=-5", "bytes=999999-"):
        s.call(f"range {wanted}", "Pat", "GET", f"/api/attachments/{manual['id']}", headers={"Range": wanted})

    # Asking only whether a file changed
    s.call("unchanged manual", "Pat", "GET", f"/api/attachments/{manual['id']}",
           headers={"If-None-Match": s.etag_of("manual as Pat: file")})
    s.call("changed manual", "Pat", "GET", f"/api/attachments/{manual['id']}", headers={"If-None-Match": '"another"'})
    for who in ("Pat" + OUTSIDE, "Kim"):
        s.call(f"unchanged receipt as {who}", who, "GET", f"/api/attachments/{hidden['id']}",
               headers={"If-None-Match": s.etag_of("hidden as Pat: file")})

    # The cover, and the files' kinds
    patch("cover", "Pat", washer, {"cover_id": photo["id"]})
    patch("cover not a photo", "Pat", washer, {"cover_id": manual["id"]})
    patch("cover of another thing", "Pat", washer, {"cover_id": webp["id"]})
    patch("cover of the bike", "Kim", bike, {"cover_id": heic["id"]})

    def kind(step, who, attachment, sent):
        s.call(f"kind: {step}", who, "PATCH", f"/api/attachments/{attachment['id']}", sent)

    kind("to photo", "Pat", png, {"kind": "PHOTO"})
    kind("cover to other", "Kim", heic, {"kind": "OTHER"})
    s.call("see bike without cover", "Kim", "GET", f"/api/things/{bike['id']}")
    kind("pdf to photo", "Pat", manual, {"kind": "PHOTO"})
    kind("by child", "Kim", photo, {"kind": "OTHER"})
    kind("receipt by child", "Kim", own, {"kind": "WARRANTY"})
    kind("hidden receipt by child", "Kim", hidden, {"kind": "OTHER"})
    kind("to receipt outside", "Pat" + OUTSIDE, photo, {"kind": "RECEIPT"})
    kind("receipt outside", "Pat" + OUTSIDE, receipt, {"kind": "OTHER"})
    kind("unknown", "Pat", photo, {"kind": "NOTE"})
    kind("unknown key", "Pat", photo, {"kind": "PHOTO", "filename": "x"})
    kind("absent", "Pat", {"id": ABSENT}, {"kind": "OTHER"})
    patch("bike's switch on", "Pat", bike, {"price_public": True})
    kind("shown receipt by child", "Kim", hidden, {"kind": "OTHER"})
    s.call("shown receipt away by child", "Kim", "DELETE", f"/api/attachments/{hidden['id']}")
    s.call("shown receipt as Lou: file", "Lou", "GET", f"/api/attachments/{hidden['id']}")
    patch("bike's switch off", "Pat", bike, {"price_public": False})

    # The budget
    def preview(step, who, source, key):
        s.call(f"preview {step}", who, "GET", f"/api/budget/{source}/{key}")

    def take(step, who, source, key, things):
        out = s.call(f"import {step}", who, "POST", "/api/budget/things", {"source": source, "id": key, "things": things})
        return (out or {}).get("things") if isinstance(out, dict) else None

    for who in ("Pat", "Kim", "Pat" + OUTSIDE):
        for source, key in (("transactions", "t-velo"), ("transactions", "t-kueche"), ("assets", "v-kuehlschrank"),
                            ("assets", "v-sofa")):
            preview(f"{key} as {who}", who, source, key)
    preview("absent booking", "Pat", "transactions", "missing")
    preview("absent asset", "Pat", "assets", "missing")
    preview("broken booking", "Pat", "transactions", "t-stoerung")
    preview("broken asset", "Pat", "assets", "t-stoerung")
    bought = take("booking", "Pat", "transaction", "t-velo", [
        {"name": "Kinder-Velo", "owner_id": ids["Lou"], "price_cents": 34900, "budget_item_id": "i-velo"},
        {"name": "Veloschloss", "visibility": "PARENTS", "budget_item_id": "gone"}])
    fridge = take("asset", "Sam", "asset", "v-kuehlschrank", [
        {"name": "Kühlschrank", "price_cents": 119000, "purchase_date": "2026-06-11", "price_public": True,
         "fields": [{"label": "Liter", "value": "300"}]}])
    take("asset alone", "Pat", "asset", "v-sofa", [{"name": "Sofa"}])
    take("by child", "Kim", "transaction", "t-kueche", [{"name": "Znünibox", "owner_id": ids["Kim"], "price_cents": 900}])
    for step, who, source, key, things in (
        ("for another by child", "Kim", "transaction", "t-velo", [{"name": "x"}]),
        ("with an unreadable receipt", "Pat", "transaction", "t-unlesbar", [{"name": "x"}, {"name": "y"}]),
        ("wrong owner, unreadable receipt", "Pat", "transaction", "t-unlesbar", [{"name": "x", "owner_id": 99999}]),
        ("private household", "Pat", "transaction", "t-velo", [{"name": "x", "visibility": "ONLY_ME"}]),
        ("with a cover", "Pat", "transaction", "t-velo", [{"name": "x", "cover_id": photo["id"]}]),
        ("absent", "Pat", "transaction", "missing", [{"name": "x"}]),
        ("broken", "Pat", "asset", "t-stoerung", [{"name": "x"}]),
        ("outside", "Pat" + OUTSIDE, "transaction", "t-velo", [{"name": "x"}]),
        ("of nothing", "Pat", "transaction", "t-velo", []),
        ("of 21", "Pat", "transaction", "t-velo", [{"name": "x"}] * 21),
        ("bad source", "Pat", "receipt", "t-velo", [{"name": "x"}]),
        ("long id", "Pat", "transaction", "x" * 37, [{"name": "x"}]),
        ("unknown key", "Pat", "transaction", "t-velo", [{"name": "x", "shared": True}]),
    ):
        take(f"refused: {step}", who, source, key, things)
    for who in ("Pat", "Lou", "Pat" + OUTSIDE):
        for query in ("transaction=t-velo", "asset=v-kuehlschrank", "transaction=t-kueche&asset=v-sofa",
                      "transaction=missing", "", "transaction="):
            s.call(f"budget-links?{query} as {who}", who, "GET", f"/api/budget-links?{query}")
        for query in ("budget_transaction=t-velo", "budget_asset=v-kuehlschrank&disposed=all"):
            s.call(f"things?{query} as {who}", who, "GET", f"/api/things?{query}")
        for name, thing in (("booking", bought[0]), ("asset", fridge[0]), ("hidden", ring), ("not bought", lamp)):
            s.call(f"budget-link of {name} as {who}", who, "GET", f"/api/things/{thing['id']}/budget-link")
    preview("with links as Lou", "Lou", "transactions", "t-velo")
    for who in ("Pat", "Lou"):
        s.files_of(f"imported receipt as {who}", who, bought[0]["attachments"][0])
    s.files_of("imported photo", "Lou", fridge[0]["attachments"][0])

    # Disposing
    def dispose(step, who, thing, sent):
        s.call(f"dispose: {step}", who, "POST", f"/api/things/{thing['id']}/dispose", sent)

    dispose("with files", "Pat", washer, {"disposed_on": day(-3), "remove_manuals_and_photos": True})
    dispose("plain", "Kim", bike, {"disposed_on": day(0)})
    dispose("outside", "Pat" + OUTSIDE, outside, {"disposed_on": day(0)})
    dispose("by child", "Kim", lamp, {"disposed_on": day(0)})
    dispose("hidden", "Kim", ring, {"disposed_on": day(0)})
    dispose("no date", "Pat", lamp, {})
    dispose("unknown key", "Pat", lamp, {"disposed_on": day(0), "why": "x"})
    for which in ("true", "false", "all"):
        s.call(f"things?disposed={which} later", "Pat", "GET", f"/api/things?disposed={which}")
    patch("back from disposal", "Kim", bike, {"disposed_on": None})
    for who in READERS:
        s.call(f"bin after disposal as {who}", who, "GET", "/api/bin")

    # The bin
    def away(step, who, what, thing):
        s.call(f"delete: {step}", who, "DELETE", f"/api/{what}/{thing['id']}")

    def restore(step, who, what, thing):
        s.call(f"restore: {step}", who, "POST", f"/api/bin/{what}/{thing['id']}/restore")

    away("file by child", "Kim", "attachments", big)
    away("receipt outside", "Pat" + OUTSIDE, "attachments", receipt)
    away("hidden receipt by child", "Kim", "attachments", hidden)
    away("receipt", "Pat", "attachments", hidden)
    away("own file by child", "Kim", "attachments", webp)
    away("file twice", "Kim", "attachments", webp)
    away("file of a hidden thing to be", "Pat", "attachments", glass)
    away("by child", "Kim", "things", lamp)
    away("hidden", "Lou", "things", ring)
    away("absent", "Pat", "things", {"id": ABSENT})
    for who in READERS:
        s.call(f"bin with files as {who}", who, "GET", "/api/bin")
    restore("present file", "Pat", "attachments", receipt)
    restore("hidden receipt by child", "Kim", "attachments", hidden)
    restore("own file by child", "Kim", "attachments", webp)
    restore("manual", "Sam", "attachments", manual)
    restore("another's file by child", "Kim", "attachments", photo)
    restore("absent file", "Pat", "attachments", {"id": ABSENT})
    away("own file by child again", "Kim", "attachments", webp)
    patch("lamp for parents", "Pat", lamp, {"visibility": "PARENTS"})
    for name, who, thing in (("lamp", "Pat", lamp), ("bike", "Kim", bike), ("diary", "Pat", diary),
                             ("secret", "Kim", secret), ("ring", "Sam", ring)):
        away(name, who, "things", thing)
    s.call("see binned thing", "Pat", "GET", f"/api/things/{lamp['id']}")
    s.files_of("of a binned thing", "Kim", own)
    for who in READERS:
        s.call(f"bin as {who}", who, "GET", "/api/bin")
    restore("file of a binned thing", "Kim", "attachments", webp)
    restore("hidden receipt of a binned thing by its owner", "Kim", "attachments", hidden)
    restore("file of a hidden binned thing", "Lou", "attachments", glass)
    restore("receipt of a binned thing outside", "Pat" + OUTSIDE, "attachments", hidden)
    restore("another's only me", "Pat", "things", secret)
    restore("by child", "Lou", "things", bike)
    restore("not binned", "Pat", "things", washer)
    restore("absent", "Pat", "things", {"id": ABSENT})
    restore("bike", "Kim", "things", bike)
    restore("diary outside", "Pat" + OUTSIDE, "things", diary)

    # Rolf leaves: his Only me things become the parents'
    s.call("see Rolf's as Pat", "Pat", "GET", f"/api/things/{rolfs['id']}")
    hub.give_access([i for i in hub.with_access() if i != hub.ids["Rolf"]])
    s.call("users without Rolf", "Pat", "GET", "/api/users")
    s.call("see Rolf's after he left", "Pat", "GET", f"/api/things/{rolfs['id']}")
    patch("Rolf's back to only me", "Pat", rolfs, {"visibility": "ONLY_ME"})
    patch("to Rolf", "Pat", outside, {"owner_id": ids["Rolf"]})
    hub.give_access(hub.with_access())
    s.call("users with Rolf", "Pat", "GET", "/api/users")
    s.call("see Rolf's after his return", "Pat", "GET", f"/api/things/{rolfs['id']}")
    return s.records


def read_everything(base, tokens):
    """Every list, thing and file, read by everyone who may come: the records in a fixed order."""
    s = Session(base, tokens)
    things, files = set(), set()

    def note(value):
        if isinstance(value, dict):
            if "content_type" in value and "id" in value:
                files.add(value["id"])
            elif "owner_name" in value:
                things.add(value["id"])
            for v in value.values():
                note(v)
        elif isinstance(value, list):
            for v in value:
                note(v)

    for who in READERS:
        for path in ("/api/me", "/api/users", "/api/home", "/api/things?disposed=all", "/api/bin",
                     "/api/budget-links?transaction=t-velo", "/api/budget-links?asset=v-kuehlschrank"):
            note(s.call(f"{path} as {who}", who, "GET", path))
    # A list's things name no files; the answers below do
    for who in READERS:
        for key in sorted(things):
            note(s.call(f"thing {key} as {who}", who, "GET", f"/api/things/{key}"))
            s.call(f"budget-link of {key} as {who}", who, "GET", f"/api/things/{key}/budget-link")
    for who in READERS:
        for key in sorted(files):
            s.files_of(f"{key} as {who}", who, {"id": key})
    print(f"  {len(things)} things and {len(files)} files read by {len(READERS)} visitors")
    return s.records


# --- comparing ---------------------------------------------------------------------------------------------------


@dataclass
class Normaliser:
    """Makes one backend's answers comparable with the other's; keeps the numbers given to its ids. For a step in ALLOWED
    (aside) it keeps nothing: there may be more ids on one side."""

    uuids: dict
    updated: dict
    aside: bool = False

    def value(self, value):
        if isinstance(value, dict):
            out = {k: self.value(v) for k, v in value.items()}
            if value.get("content_type") == "image/jpeg" and "size" in value:
                out["size"] = "<bytes of a picture>"
            if "updated_at" in value:
                # Whether the thing counts as changed since it was last answered
                before = self.updated.get(value["id"])
                if not self.aside:
                    self.updated[value["id"]] = value["updated_at"]
                out["updated_at"] += " (moved)" if before not in (None, value["updated_at"]) else ""
            return out
        if isinstance(value, list):
            return [self.value(v) for v in value]
        if isinstance(value, str):
            if UUID.match(value):
                if self.aside:
                    return self.uuids.get(value, "<new uuid>")
                return self.uuids.setdefault(value, f"<uuid{len(self.uuids) + 1}>")
            if m := TIME.match(value):
                # The shape stays: FastAPI writes microseconds (6 digits) only when they are not zero
                return f"<time.{len(m.group(1)) - 1}>" if m.group(1) else "<time>"
        return value

    def record(self, record):
        out = {"status": record["status"], "headers": dict(record["headers"])}
        # Each file was written by its own backend
        for name in ("etag", "last-modified"):
            if name in out["headers"]:
                out["headers"][name] = "<present>"
        if "picture" in record:
            out["picture"] = record["picture"]
            out["headers"]["content-length"] = "<bytes of a picture>"
        body = record.get("body")
        if record["status"] == 422 and isinstance(body, dict) and isinstance(body.get("detail"), list):
            # Request validation: the status, the codes the page reads (Value error, <code>) and the places, not
            # Pydantic's wording
            out["codes"] = sorted(m.group(1) for e in body["detail"]
                                  if (m := re.search(r"Value error, (\w+)", str(e.get("msg", "")))))
            out["loc"] = sorted((e.get("loc") for e in body["detail"]), key=str)
        elif "body" in record:
            out["body"] = self.value(body)
        return out


def normalised(records):
    """step -> its comparable answer."""
    kept = Normaliser({}, {})
    out = {}
    for record in records:
        assert record["step"] not in out, f"two steps are called {record['step']}"
        out[record["step"]] = Normaliser(kept.uuids, kept.updated, aside=record["step"] in ALLOWED).record(record)
    return out


def faults(records):
    """What is wrong in one backend's fresh session by itself: a time that isn't of this session (in UTC), a size that
    isn't the file's."""
    found = []

    def within(record, name, moment, start):
        _, end = map(datetime.fromisoformat, record["between"])
        if not start <= moment <= end:
            found.append(f"{record['step']}: {name} {moment} is not between {start} and {end} (UTC)")

    for record in records:
        start = datetime.fromisoformat(record["between"][0])
        if written := record["headers"].get("last-modified"):
            within(record, "Last-Modified", parsedate_to_datetime(written).replace(tzinfo=None), start.replace(microsecond=0))
        for part in parts(record.get("body")):
            for name, value in part.items():
                if not isinstance(value, str) or not TIME.match(value):
                    continue
                moment = datetime.fromisoformat(value)
                if name == "purge_on":
                    if moment != datetime.fromisoformat(part["deleted_at"]) + timedelta(days=30):
                        found.append(f"{record['step']}: purge_on {value} is not 30 days after {part['deleted_at']}")
                else:
                    within(record, name, moment, start)
            if "content_type" in part and "size" in part and part["size"] != record["lengths"][part["id"]]:
                found.append(f"{record['step']}: size {part['size']}, but the file's is {record['lengths'][part['id']]}")
    return found


def differences(a, b, path="", names=("Python", "Go")):
    """Paths where a and b differ; a picture's size may differ by 1 px, its colours a little."""
    if isinstance(a, dict) and isinstance(b, dict):
        found = []
        for key in sorted(set(a) | set(b)):
            if key not in a:
                found.append(f"{path}/{key}: only {names[1]} has it: {b[key]!r}")
            elif key not in b:
                found.append(f"{path}/{key}: only {names[0]} has it: {a[key]!r}")
            else:
                found += differences(a[key], b[key], f"{path}/{key}", names)
        return found
    if isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            return [f"{path}: {len(a)} entries != {len(b)}"]
        return [d for i, (x, y) in enumerate(zip(a, b)) for d in differences(x, y, f"{path}/{i}", names)]
    tolerance = 1 if path.startswith("/picture/size/") else 12 if path.startswith("/picture/corners/") else 0
    if type(a) is type(b) and (a == b or tolerance and abs(a - b) <= tolerance):  # 0 is not False, 1 not 1.0
        return []
    return [f"{path}: {a!r} != {b!r}"]


@dataclass
class Answers:
    """A difference the Go backend has on purpose: at this step exactly these two whole answers. A text names another step
    of the same backend, whose answer it must be."""

    reason: str
    python: dict | str
    go: dict | str

    def wrong(self, a, b, all_a, all_b):
        python = all_a[self.python] if isinstance(self.python, str) else self.python
        go = all_b[self.go] if isinstance(self.go, str) else self.go
        return differences(python, a, names=("what is allowed", "Python")) + differences(go, b, names=("what is allowed", "Go"))


@dataclass
class Parts:
    """A difference the Go backend has on purpose in parts of an answer: path -> exactly these two values (colours may be
    off by 2). Everything else must be equal."""

    reason: str
    paths: dict

    def wrong(self, a, b, all_a, all_b):
        found = []
        a, b = json.loads(json.dumps([a, b]))
        for path, expected in self.paths.items():
            *way, last = path.strip("/").split("/")
            for answer, want, name in zip((a, b), expected, ("Python", "Go")):
                for key in way:
                    answer = answer.get(key, {})
                have = answer.pop(last, None)
                if not (not differences(want, have) or path == "/picture/corners" and have and close(have, want)):
                    found.append(f"{path}: {name} answered {have!r}, allowed is {want!r}")
        return found + differences(a, b)


def close(corners, colour):
    return all(abs(have - want) <= 2 for corner in corners for have, want in zip(corner, colour, strict=True))


def json_answer(status, body):
    return {"status": status, "headers": {"content-type": "application/json"}, "body": body}


def error(status, code):
    return json_answer(status, {"detail": code})


def invalid(*loc):
    return {"status": 422, "headers": {"content-type": "application/json"}, "codes": [], "loc": [list(loc)]}


NOT_SENT = "a filter sent empty counts as not sent; the page never sends one"
ON_WHITE = "what is transparent becomes white, so black drawings on it stay readable (Python: black)"
HIDDEN = "a hidden file is absent, also when its thing is in the bin (Python's answer tells that it exists)"
NO_TYPE = "an empty answer (204) has no Content-Type"
PAST_THE_END = "a range past a file's end: Go says so in words, with the file's own headers; status and Content-Range are equal"
UNCHANGED = "a browser that has the file already gets a 304 (Python sends it again)"
PLACES = "a 422's places (loc), which the page doesn't read: null is refused twice over, broken JSON without its position"
PAST_THE_END_HEADERS = {"content-range": f"bytes */{len(PDF)}", "content-type": "text/plain; charset=utf-8"}
MANUAL_NAME = "inline; filename*=utf-8''Anleitung%20%E2%80%9Eneu%E2%80%9C.pdf"
ALLOWED = {
    "upload damaged exif": Answers(
        "a photo whose EXIF is damaged is still a photo (Python doesn't take it: Pillow trips over this one, a 500)",
        {"status": 500, "headers": {"content-type": "text/plain; charset=utf-8", "content-length": "21"},
         "body": "Internal Server Error"},
        json_answer(201, {
            "id": "<new uuid>", "kind": "PHOTO", "filename": "x.jpg", "content_type": "image/jpeg",
            "size": "<bytes of a picture>", "has_thumbnail": True, "uploaded_by": 3, "created_at": "<time.6>"})),
    "restore: hidden receipt of a binned thing by its owner": Answers(
        HIDDEN, error(409, "thing_in_bin"), error(404, "attachment_not_found")),
    "restore: receipt of a binned thing outside": Answers(
        HIDDEN, error(409, "thing_in_bin"), error(404, "attachment_not_found")),
    "restore: file of a hidden binned thing": Answers(
        HIDDEN, error(404, "thing_not_found"), error(404, "attachment_not_found")),
    "things?owner=": Answers(NOT_SENT, json_answer(200, []), "things Pat again"),
    "things?warranty=": Answers(NOT_SENT, invalid("query", "warranty"), "things Pat again"),
    "things?disposed=": Answers(NOT_SENT, invalid("query", "disposed"), "things Pat again"),
    "unchanged manual": Answers(
        UNCHANGED, "manual as Pat: file",
        {"status": 304, "headers": {
            "cache-control": "private", "content-disposition": MANUAL_NAME, "etag": "<present>",
            "x-content-type-options": "nosniff"}, "body": ""}),
    "create refused: null name": Parts(
        PLACES, {"/loc": ([["body", "name"]], [["body", "name"], ["body", "name"]])}),
    "create refused: no JSON": Parts(PLACES, {"/loc": ([["body", 1]], [["body"]])}),
} | {
    f"glass as {who}: {what}": Parts(ON_WHITE, {"/picture/corners": ((0, 0, 0), (255, 255, 255))})
    for who in READERS for what in ("file", "thumbnail")
} | {
    step: Answers(
        NO_TYPE, {"status": 204, "headers": {"content-type": "application/json"}, "body": ""},
        {"status": 204, "headers": {}, "body": ""})
    for step in (
        "away with the damaged photo", "delete: receipt", "delete: own file by child",
        "delete: file of a hidden thing to be", "delete: own file by child again", "delete: lamp", "delete: bike",
        "delete: diary", "delete: secret", "delete: ring",
    )
} | {
    "range bytes=999999-": Answers(
        PAST_THE_END,
        {"status": 416, "headers": PAST_THE_END_HEADERS | {"content-length": "0"}, "body": ""},
        {"status": 416, "headers": PAST_THE_END_HEADERS | {
            "content-length": "33", "x-content-type-options": "nosniff", "content-disposition": MANUAL_NAME,
        }, "body": "invalid range: failed to overlap\n"}),
}
# Not seen here: the people are refreshed beside a request (the session asks /api/users, which waits, after each change in
# the hub), and an import is one transaction (a failed one leaves nothing in both backends).


def compare(python, go):
    """Prints how the two runs of the session differ; returns how often."""
    a, b = normalised(python), normalised(go)
    found, allowed, steps_of = 0, {}, {}
    for step in a:
        if rule := ALLOWED.get(step):
            # A difference that is gone isn't what is allowed either
            here = rule.wrong(a[step], b[step], a, b)
            if not here:
                allowed[rule.reason] = allowed.get(rule.reason, 0) + 1
        else:
            here = differences(a[step], b[step])
        for d in here:
            steps_of.setdefault(d, []).append(step)
        found += len(here)
    for d, steps in steps_of.items():
        print(f"DIFFERENCE {d}  (Python vs Go)\n    at {len(steps)} step(s): {'; '.join(steps)}")
    for reason, count in allowed.items():
        print(f"  allowed ({count}x): {reason}")
    if unknown := set(ALLOWED) - set(a):
        print(f"DIFFERENCE listed in ALLOWED, but no such step: {sorted(unknown)}")
        found += len(unknown)
    for name, records in (("Python", python), ("Go", go)):
        for fault in faults(records):
            print(f"FAULT of {name}, {fault}")
            found += 1
    print(f"{len(a)} answers compared, {found} difference(s) or fault(s)")
    return found


def compare_exactly(author, reader, names):
    """Two readings of the same data: all the same, ids, times and the files' bytes included."""
    found = 0
    if [r["step"] for r in author] != [r["step"] for r in reader]:
        print(f"DIFFERENCE {names}: other things or files were found")
        found += 1
    by_step = {r["step"]: r for r in reader}
    for record in author:
        other = by_step.get(record["step"])
        if other is None:
            continue
        # Each server words its ETags its own way
        for side in (record, other):
            if "etag" in side["headers"]:
                side["headers"]["etag"] = "<present>"
        for d in differences(record, other):
            print(f"DIFFERENCE {names}, {record['step']}: {d}")
            found += 1
    print(f"{names}: {len(author)} answers compared, {found} difference(s)")
    return found


# --- the modes ---------------------------------------------------------------------------------------------------


class Covered:
    """The routes and error codes seen so far, kept in the state folder from mode to mode."""

    def __init__(self, state):
        self.path = state / "covered.json"
        seen = json.loads(self.path.read_text()) if self.path.exists() else {"routes": [], "codes": []}
        self.routes, self.codes = set(seen["routes"]), set(seen["codes"])
        paths = json.loads((ROOT / "frontend/openapi.json").read_text())["paths"]
        self.all_routes = {f"{method.upper()} {path}" for path, methods in paths.items() for method in methods}
        refusal = re.compile(r'(?:api_error\([^"]*|NotFound\(|Forbidden\(|Refused\(|Conflict\(|BudgetUnavailable\()"([a-z_]+)"')
        self.all_codes = {code for file in (ROOT / "backend/app").glob("*.py") for code in refusal.findall(file.read_text())}

        if not self.all_routes or not self.all_codes:
            sys.exit("no routes in frontend/openapi.json or no error codes in backend/app: the coverage would say nothing")

    def note(self, records):
        fixed_first = sorted(self.all_routes, key=lambda route: route.count("{"))
        for record in records:
            for route in fixed_first:
                if re.fullmatch(re.sub(r"\{\w+\}", "[^/]+", route), f"{record['method']} {record['path']}"):
                    self.routes.add(route)
                    break
            detail = record["body"].get("detail") if isinstance(record.get("body"), dict) else None
            if isinstance(detail, str):
                self.codes.add(detail)
        self.path.write_text(json.dumps({"routes": sorted(self.routes), "codes": sorted(self.codes)}))

    def missing(self):
        gaps = sorted(self.all_routes - self.routes) + sorted(self.all_codes - self.codes)
        for gap in gaps:
            print(f"NOT COVERED: {gap}")
        print(f"{len(self.all_routes & self.routes)} of {len(self.all_routes)} routes and "
              f"{len(self.all_codes & self.codes)} of {len(self.all_codes)} error codes covered")
        return len(gaps)


def no_budget(base, tokens):
    s = Session(base, tokens)
    s.call("preview booking", "Pat", "GET", "/api/budget/transactions/t-velo")
    s.call("preview asset", "Pat", "GET", "/api/budget/assets/v-sofa")
    s.call("import", "Pat", "POST", "/api/budget/things", {"source": "asset", "id": "v-sofa", "things": [{"name": "x"}]})
    s.call("preview outside", "Pat" + OUTSIDE, "GET", "/api/budget/transactions/t-velo")
    linked = s.call("things of the booking", "Pat", "GET", "/api/things?budget_transaction=t-velo")
    s.call("linked thing", "Pat", "GET", f"/api/things/{linked[0]['id']}")
    s.call("link back", "Pat", "GET", f"/api/things/{linked[0]['id']}/budget-link")
    return s.records


def no_hub(base, tokens):
    s = Session(base, tokens)
    s.call("known login", "Pat", "GET", "/api/me")
    s.call("new login", "Sam", "GET", "/api/me")
    s.call("new login outside", "Kim" + OUTSIDE, "GET", "/api/things")
    s.call("users", "Pat", "GET", "/api/users")
    return s.records


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("mode", choices=("session", "swapped", "no-budget", "no-hub"))
    parser.add_argument("--state", required=True, type=Path, help="the folder kept between the modes")
    parser.add_argument("--hub", required=True)
    parser.add_argument("--python", required=True)
    parser.add_argument("--go", required=True)
    args = parser.parse_args()
    kept = args.state / "readings.json"
    covered = Covered(args.state)
    if args.mode == "session":
        hub = Hub(args.hub, args.state)
        tokens = hub.set_up()
        runs = [run(base, tokens, hub) for base in (args.python, args.go)]
        for records in runs:
            covered.note(records)
        (args.state / "session.json").write_text(json.dumps(dict(zip(("python", "go"), runs))))
        found = compare(*runs)
        kept.write_text(json.dumps({
            "tokens": tokens, "python": read_everything(args.python, tokens), "go": read_everything(args.go, tokens)}))
        return DIFFERENT if found else 0
    before = json.loads(kept.read_text())
    tokens = before["tokens"]
    if args.mode == "swapped":
        found = compare_exactly(before["go"], read_everything(args.python, tokens), "Python on Go's data")
        found += compare_exactly(before["python"], read_everything(args.go, tokens), "Go on Python's data")
        return DIFFERENT if found else 0
    probe = no_budget if args.mode == "no-budget" else no_hub
    runs = [probe(base, tokens) for base in (args.python, args.go)]
    for records in runs:
        covered.note(records)
    found = 0
    a, b = (dict(zip([r["step"] for r in records], records)) for records in runs)
    for step in a:
        for d in differences(Normaliser({}, {}).record(a[step]), Normaliser({}, {}).record(b[step])):
            print(f"DIFFERENCE {step}: {d}  (Python vs Go)")
            found += 1
    print(f"{args.mode}: {len(a)} answers compared, {found} difference(s)")
    if args.mode == "no-hub":
        found += covered.missing()
    return DIFFERENT if found else 0


if __name__ == "__main__":
    sys.exit(main())
