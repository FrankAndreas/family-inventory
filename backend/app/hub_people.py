"""The inventory's people come from the family hub, as in the meal planner.

Everyone the hub lets use the inventory gets a row here, linked by `hub_id`; name, role, language and theme follow the
hub. A row the hub no longer lists is hidden (`is_active` False), until the person comes back; what they own stays,
their Only me things become Parents."""

import threading
import time

from sqlalchemy.exc import IntegrityError
from sqlalchemy.orm import Session

from . import hub, models

REFRESH_SECONDS = 60
# After the hub failed to answer, the next try waits this long (requests go on with the people kept here)
BACKOFF_SECONDS = 10

# A condition, so a request can wait for a refresh that another one is running (wait_for_running)
_lock = threading.Condition()
# When the last refresh finished (time.monotonic()); None: not yet. Not 0.0: monotonic counts from the machine's start,
# so on a machine up for less than a minute 0.0 would look like a refresh a moment ago
_last: float | None = None
_running = False


def forget() -> None:
    """Refresh at the next chance (tests)."""
    global _last
    _last = None


def refresh(db: Session, login: hub.Login, force: bool = False) -> bool:
    """Take the inventory's people from the hub, at most every REFRESH_SECONDS unless forced. Asked with the login of the
    person using the app; when the hub answers no one (that person has no access), nothing changes. One refresh at a
    time: other requests meanwhile go on with the people kept here instead of waiting for a slow hub.
    Returns whether it went to the hub (False: skipped)."""
    global _last, _running
    with _lock:
        if _running or (not force and _last is not None and time.monotonic() - _last < REFRESH_SECONDS):
            return False
        _running = True
    try:
        try:
            people = hub.client.fetch_people(login)
        except hub.HubUnavailable:
            with _lock:
                _last = time.monotonic() - REFRESH_SECONDS + BACKOFF_SECONDS
            raise
        if not people:
            return True
        with _lock:
            try:
                _apply(db, people)
            except IntegrityError:
                # Another process got there first: start from what it wrote
                db.rollback()
                _apply(db, people)
            _last = time.monotonic()
        return True
    finally:
        with _lock:
            _running = False
            _lock.notify_all()


def wait_for_running(timeout: float) -> None:
    """Until a refresh another request is running has finished, at most `timeout` seconds. Only for a person the app
    doesn't know yet: their first requests often come together, and the one that didn't refresh would answer "no
    access" a moment before the other one adds them (app integration review 2026-11-07, as in the budget app).
    Everyone else goes on without waiting (one refresh at a time)."""
    with _lock:
        _lock.wait_for(lambda: not _running, timeout)


def _set_name(row: models.User, name: str) -> None:
    row.name, row.name_key = name, name.strip().casefold()


def _apply(db: Session, people: list[hub.HubPerson]) -> None:
    rows = db.query(models.User).all()
    by_hub = {row.hub_id: row for row in rows}
    matched = {person.id: by_hub[person.id] for person in people if person.id in by_hub}
    listed = {row.id for row in matched.values()}
    hub_name = {row.id: person.name for person in people if (row := matched.get(person.id)) is not None}

    # Names are unique here too: before renaming, every row in the way steps aside (names may be swapped in the hub,
    # or a hidden person's name taken by someone new, who then keeps it)
    wanted = {name.strip().casefold() for name in hub_name.values()} | {
        person.name.strip().casefold() for person in people if person.id not in matched
    }
    for row in rows:
        if row.id in listed and row.name != hub_name[row.id]:
            _set_name(row, f"~{row.id}")
        elif row.id not in listed and row.name_key in wanted:
            _set_name(row, f"{row.name} ({row.id})")
    db.flush()

    for person in people:
        row = matched.get(person.id)
        if row is None:
            row = models.User(hub_id=person.id)
            db.add(row)
        _set_name(row, person.name)
        row.role = models.UserRole(person.role)
        row.language = person.language if person.language in ("de", "en") else None
        row.theme = person.theme
        row.is_active = True
    removed = [row.id for row in rows if row.id not in listed and row.is_active]
    for row in rows:
        if row.id not in listed:
            row.is_active = False
    if removed:
        # Nothing stays invisible for ever (spec): a removed person's Only me things go to the parents. One-way: back
        # in the hub, the person finds them as Parents
        db.query(models.Thing).filter(
            models.Thing.owner_id.in_(removed), models.Thing.visibility == models.Visibility.ONLY_ME
        ).update({models.Thing.visibility: models.Visibility.PARENTS}, synchronize_session=False)
    db.commit()
