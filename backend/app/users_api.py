"""Who is logged in, and the inventory's people. They come from the family hub: login, name, role and language are
managed there; the inventory only reads them."""

from fastapi import APIRouter, Depends, Request
from sqlalchemy.orm import Session

from . import auth, config, hub, hub_people, models, schemas
from .database import get_db
from .http_errors import api_error

router = APIRouter(tags=["users"])


@router.get("/config", response_model=schemas.ConfigOut)
def public_config(request: Request):
    """What the pages need before anyone is logged in (e.g. "no access"): where the hub is (to log in), where logging
    out goes (at home the hub's logout page, which ends the login for every app; from outside Cloudflare Access's) and
    the language for browsers that speak neither German nor English."""
    outside = auth.TUNNEL_HEADER in request.headers
    public_url = hub.client.public_url()
    return schemas.ConfigOut(
        hub_public_url=public_url,
        logout_url="/cdn-cgi/access/logout" if outside else f"{public_url}/logout",
        default_language=config.default_language(),
    )


@router.get("/me", response_model=schemas.MeOut)
def me(viewer: auth.Viewer = Depends(auth.get_viewer)):
    user = viewer.user
    return schemas.MeOut(
        id=user.id,
        name=user.name,
        role=user.role,
        language=user.language or config.default_language(),
        theme=user.theme or "aurora",
        outside=viewer.outside,
    )


@router.get("/users", response_model=list[schemas.PersonOut])
def list_users(request: Request, _viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    """The people the hub lists for the inventory, for the owner picker: the hub's current state, not the one of up to
    a minute ago."""
    login, _ = auth.request_login(request)
    if login:
        try:
            hub_people.refresh(db, login, force=True)
        except hub.HubUnavailable:
            raise api_error(503, "hub_unavailable") from None
    active = db.query(models.User).filter(models.User.is_active.is_(True)).order_by(models.User.name_key)
    return [schemas.PersonOut(id=u.id, name=u.name, role=u.role) for u in active]
