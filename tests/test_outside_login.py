"""From outside (through the Cloudflare tunnel) the Cloudflare Access login counts, passed on to the family hub.
Invented people."""

import fake_hub
from helpers import ADMIN, CSRF, OUTSIDE, bearer, login, outside


def test_cloudflare_login_from_outside(client):
    found = client.get("/api/me", headers=outside())
    assert found.status_code == 200 and found.json()["name"] == ADMIN


def test_a_hub_login_counts_for_nothing_outside(client):
    # A hub token or cookie arriving through the tunnel can only be a stolen home login
    assert client.get("/api/me", headers={**OUTSIDE, **bearer(fake_hub.token(ADMIN))}).status_code == 401
    client.cookies.set("hub_session", fake_hub.token(ADMIN))
    assert client.get("/api/me", headers=OUTSIDE).status_code == 401


def test_changes_from_outside_need_the_header(client, change_route):
    refused = client.post(change_route, headers=outside())
    assert refused.status_code == 403 and refused.json()["detail"] == "csrf"
    assert client.post(change_route, headers=outside(**CSRF)).status_code == 200


def test_unknown_to_the_hub_from_outside(client):
    # Cloudflare let the address in, but the hub knows no one with it (not confirmed there)
    response = client.get("/api/me", headers=outside("Nobody"))
    assert response.status_code == 403 and response.json()["detail"] == "no_access"


def test_me_says_outside(client):
    assert client.get("/api/me", headers=outside()).json()["outside"] is True
    assert client.get("/api/me", headers=login(client)).json()["outside"] is False
