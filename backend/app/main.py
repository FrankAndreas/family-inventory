import logging
from contextlib import asynccontextmanager

from fastapi import FastAPI, Request
from fastapi.encoders import jsonable_encoder
from fastapi.exceptions import RequestValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from sqlalchemy.engine import Engine

from . import (
    attachments_api,
    bin as bin_rules,
    bin_api,
    budget_api,
    config,
    database,
    database_setup,
    hub,
    things_api,
    users_api,
)
from . import timeutil
from .errors import Refused, detail

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
logger = logging.getLogger(__name__)


def start(engine: Engine) -> None:
    """On start, not on import: the database's folder and its schema (Alembic migrations in app/migrations); the
    people come from the family hub."""
    database.ensure_sqlite_folder(engine.url)
    database_setup.setup(engine)
    with database.SessionLocal() as db:
        bin_rules.purge_if_due(db, timeutil.utcnow())
    logger.info(
        "Family hub: %s (logins at %s, app key %s)", hub.client.hub_url(), hub.client.public_url(), hub.client.app_key()
    )


@asynccontextmanager
async def lifespan(_app: FastAPI):
    start(database.engine)
    yield


app = FastAPI(title="Family Inventory API", version="0.1.0", lifespan=lifespan)


@app.exception_handler(RequestValidationError)
async def validation_error(_request: Request, exc: RequestValidationError) -> JSONResponse:
    """FastAPI's 422, without the values that were sent."""
    errors = [{k: v for k, v in error.items() if k != "input"} for error in exc.errors()]
    return JSONResponse(status_code=422, content={"detail": jsonable_encoder(errors)})


@app.exception_handler(Refused)
async def refused(_request: Request, exc: Refused) -> JSONResponse:
    """A rule outside the routes said no: answered like the routes' own errors (api_error)."""
    return JSONResponse(status_code=exc.status, content={"detail": detail(exc.code, **exc.params)})


app.include_router(users_api.router, prefix="/api")
app.include_router(things_api.router, prefix="/api")
app.include_router(attachments_api.router, prefix="/api")
app.include_router(bin_api.router, prefix="/api")
app.include_router(budget_api.router, prefix="/api")

# Only the browser tests need this (their frontend runs on a port of its own); in Docker, nginx serves both
if config.env("CORS_ORIGINS"):
    app.add_middleware(
        CORSMiddleware,
        allow_origins=config.env("CORS_ORIGINS").split(","),
        allow_methods=["*"],
        allow_headers=["*"],
        expose_headers=["X-Hub-Renew"],
    )


@app.get("/health")
def health():
    return {"status": "ok"}
