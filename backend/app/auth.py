"""Who is logged in: the family hub's login, as in the meal planner.

At home the browser sends the hub's cookie `hub_session` (set for local.<domain>, so every family app gets it); tests
and scripts may send the same token as `Authorization: Bearer`. The hub says whose login it is and whether they may
use the inventory; the inventory's people come from the hub too (hub_people.py). From outside (through the Cloudflare
tunnel) the Viewer says so, and the rules about what an outside viewer sees build on it."""

import logging
from dataclasses import dataclass

from fastapi import Depends, Request, Response, status
from fastapi.concurrency import run_in_threadpool
from sqlalchemy.orm import Session

from . import database, hub, hub_people, models
from .http_errors import api_error

logger = logging.getLogger(__name__)

# The login theme a people refresh was last forced for, per person and login: one person's logins
# on several devices can carry different looks and mustn't take turns forcing (family-sized, so never pruned)
_forced_for: dict[tuple[int, str], str] = {}

COOKIE = "hub_session"
# With the cookie, a change must carry this header: another site can make the browser send the cookie (sibling apps
# share the site), but not a custom header without this app allowing it
CSRF_HEADER = "X-Requested-With"
CSRF_VALUE = "inventory"
SAFE_METHODS = {"GET", "HEAD", "OPTIONS"}
TUNNEL_HEADER = "Cf-Connecting-Ip"
# From outside, Cloudflare Access sends the login it checked (the person's e-mail code) in this header
CLOUDFLARE_HEADER = "Cf-Access-Jwt-Assertion"
# The hub login is in its last week: the page sends the browser once through the hub, which renews it (api.ts)
RENEW_HEADER = "X-Hub-Renew"


def request_token(request: Request) -> tuple[str | None, bool]:
    """The hub token of the request, and whether it came as the cookie."""
    scheme, _, value = request.headers.get("Authorization", "").partition(" ")
    if scheme.lower() == "bearer" and value.strip():
        return value.strip(), False
    cookie = request.cookies.get(COOKIE)
    return (cookie, True) if cookie else (None, False)


def request_login(request: Request) -> tuple[hub.Login | None, bool]:
    """The request's login, and whether a change needs the header. From outside (Cloudflare sets Cf-Connecting-Ip on
    everything through its tunnel) only Cloudflare Access's login counts: a hub login arriving that way can only be a
    stolen home cookie (family-hub README, "For apps"), and Cloudflare's own cookie comes with every request. At home
    the hub's token; a Cloudflare token there is passed on as one and is no login."""
    outside_ip = request.headers.get(TUNNEL_HEADER)
    if outside_ip is not None:
        assertion = request.headers.get(CLOUDFLARE_HEADER)
        return (hub.Login(assertion, outside_ip=outside_ip) if assertion else None), True
    token, from_cookie = request_token(request)
    return (hub.Login(token) if token else None), from_cookie


def _not_logged_in():
    error = api_error(status.HTTP_401_UNAUTHORIZED, "not_logged_in")
    error.headers = {"WWW-Authenticate": "Bearer"}
    return error


def _active(db: Session, hub_id: int) -> models.User | None:
    return db.query(models.User).filter(models.User.hub_id == hub_id, models.User.is_active.is_(True)).first()


def _resolve(request: Request, db: Session) -> tuple[models.User, bool]:
    """The person behind the request's login, and whether the hub login asks to be renewed. Blocking (the hub, the
    database): runs in a worker thread."""
    login, needs_header = request_login(request)
    outside = TUNNEL_HEADER in request.headers
    if login is None:
        raise _not_logged_in()
    if needs_header and request.method not in SAFE_METHODS and request.headers.get(CSRF_HEADER) != CSRF_VALUE:
        raise api_error(status.HTTP_403_FORBIDDEN, "csrf")
    try:
        session = hub.client.session(login)
        person = session.person
        if person is None:
            # Outside, Cloudflare let the address in, but the hub knows no one with it (not confirmed there)
            raise api_error(status.HTTP_403_FORBIDDEN, "no_access") if outside else _not_logged_in()
        if not session.access:
            raise api_error(status.HTTP_403_FORBIDDEN, "no_access")
        forced_key = (person.id, hub.client._key(login))
        hub_people.refresh(db, login)
        user = _active(db, person.id)
        if user is None:
            # Given access a moment ago: the people kept here are older than that
            hub_people.refresh(db, login, force=True)
            user = _active(db, person.id)
        if user is None:
            # Another request of theirs was refreshing at the same moment: wait for it, then look again
            hub_people.wait_for_running(hub.TIMEOUT_SECONDS)
            user = _active(db, person.id)
        # The hub's role may be newer than the row's (refreshed once a minute). Inside the try: a hub that doesn't
        # answer now is a 503, not an error 500 (app integration review 2026-11-07)
        if user is not None and user.role != models.UserRole(person.role):
            hub_people.refresh(db, login, force=True)
            db.refresh(user)
        elif user is not None and user.theme != person.theme and _forced_for.get(forced_key) != person.theme:
            # The look (theme) picked in the hub a moment ago: the people kept here don't have it yet. The kept login
            # can also be older than the people: during an outage the person kept here still answers. Once per person
            # and login theme: when the login is the older one, another refresh can't settle it
            ran = True
            try:
                ran = hub_people.refresh(db, login, force=True)
            except hub.HubUnavailable:
                pass
            if ran:
                _forced_for[forced_key] = person.theme
            else:
                # Skipped, another refresh is running and may have fetched before the change: wait, and force again
                # at the next request
                hub_people.wait_for_running(hub.TIMEOUT_SECONDS)
            db.refresh(user)
        elif user is not None and user.theme == person.theme:
            # Settled: a look set back to an earlier one must be forced anew
            _forced_for.pop(forced_key, None)
    except hub.HubUnavailable as error:
        logger.warning("The family hub can't be reached (%s)", error)
        raise api_error(status.HTTP_503_SERVICE_UNAVAILABLE, "hub_unavailable") from None
    if user is None:
        raise api_error(status.HTTP_403_FORBIDDEN, "no_access")
    return user, session.renew


async def get_current_user(
    request: Request, response: Response, db: Session = Depends(database.get_db)
) -> models.User:
    user, renew = await run_in_threadpool(_resolve, request, db)
    if renew:
        response.headers[RENEW_HEADER] = "1"
    return user


@dataclass(frozen=True)
class Viewer:
    """Who is looking, and from where: the visibility rules need both."""

    user: models.User
    outside: bool

    @property
    def id(self) -> int:
        return self.user.id

    @property
    def is_parent(self) -> bool:
        return self.user.is_parent


async def get_viewer(request: Request, response: Response, db: Session = Depends(database.get_db)) -> Viewer:
    user = await get_current_user(request, response, db)
    return Viewer(user, outside=TUNNEL_HEADER in request.headers)
