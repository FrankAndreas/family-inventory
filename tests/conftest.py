import os
import sys
import tempfile
from pathlib import Path

# Point the app at a throwaway database and data folder before it is imported, so tests never touch ./data
_tmp = tempfile.mkdtemp()
os.environ["DATABASE_URL"] = f"sqlite:///{_tmp}/test.db"
os.environ["DATA_DIR"] = _tmp
os.environ["DEFAULT_LANGUAGE"] = "de"
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "backend"))
sys.path.insert(0, str(Path(__file__).resolve().parent))

import pytest  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

import fake_budget  # noqa: E402
import fake_hub  # noqa: E402
from app import budget, database, hub, hub_people, models  # noqa: E402
from app.main import app  # noqa: E402
from helpers import ADMIN, login  # noqa: E402


@pytest.fixture(autouse=True)
def fresh_db(tmp_path, monkeypatch):
    """Every test starts with an empty database (the people come from the family hub) and its own files folder."""
    monkeypatch.setenv("DATA_DIR", str(tmp_path))
    models.Base.metadata.drop_all(bind=database.engine)
    models.Base.metadata.create_all(bind=database.engine)
    yield


@pytest.fixture(autouse=True)
def family_hub(monkeypatch):
    """A fake family hub instead of the real one (tests/fake_hub.py), with the parent Admin."""
    fake = fake_hub.FakeHub(hub.client, on_change=hub_people.forget)
    monkeypatch.setattr(fake_hub, "current", fake, raising=False)
    monkeypatch.setattr(hub.client, "transport", fake)
    fake.add(ADMIN, "PARENT")
    yield fake
    hub.client.forget()
    hub_people.forget()
    # Hub ids start at 1 in every test: no forced-refresh memory from the last one
    from app import auth

    auth._forced_for.clear()


@pytest.fixture(autouse=True)
def family_budget(monkeypatch):
    """A fake family budget instead of the real one (tests/fake_budget.py), switched on."""
    fake = fake_budget.FakeBudget()
    monkeypatch.setenv("BUDGET_URL", fake.base)
    monkeypatch.setenv("BUDGET_PUBLIC_URL", "http://budget.local.test")
    monkeypatch.setattr(budget.client, "transport", fake)
    return fake


@pytest.fixture
def db():
    with database.SessionLocal() as session:
        yield session


@pytest.fixture
def client():
    return TestClient(app)


@pytest.fixture
def admin_headers(client):
    return login(client)


@pytest.fixture
def today(monkeypatch):
    """Fix "today" (default Friday 2026-10-30); call the fixture's result with another date to move it."""
    from datetime import date

    from app import timeutil

    current = {"day": date(2026, 10, 30)}
    monkeypatch.setattr(timeutil, "today", lambda: current["day"])

    def set_day(day):
        current["day"] = day

    set_day.day = lambda: current["day"]
    return set_day


@pytest.fixture
def change_route():
    """A POST route behind the login, for the tests of the change header: this task has no route that changes
    anything yet. Removed again afterwards."""
    from fastapi import Depends

    from app import auth

    @app.post("/api/_test/change")
    def change(_viewer: auth.Viewer = Depends(auth.get_viewer)):
        return {"changed": True}

    route = app.router.routes[-1]
    yield "/api/_test/change"
    app.router.routes.remove(route)


@pytest.fixture
def now(monkeypatch):
    """Fix the moment (default 2026-10-30 12:00 UTC, naive like the database's); call the result with another
    datetime to move it. For the bin's 30 days and its hourly purge."""
    from datetime import datetime

    from app import timeutil

    current = {"at": datetime(2026, 10, 30, 12, 0)}
    monkeypatch.setattr(timeutil, "utcnow", lambda: current["at"])

    def set_moment(moment):
        current["at"] = moment

    set_moment.at = lambda: current["at"]
    return set_moment


@pytest.fixture(autouse=True)
def fresh_purge_clock(monkeypatch):
    """The hourly purge remembers when it last ran; every test starts as if it never had."""
    from app import bin as bin_rules

    monkeypatch.setattr(bin_rules, "last_purge", None)
