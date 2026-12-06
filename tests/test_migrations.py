from alembic import command
from sqlalchemy import create_engine, inspect

from app import database_setup, models


def _migrated(tmp_path):
    engine = create_engine(f"sqlite:///{tmp_path}/m.db")
    database_setup.setup(engine)
    return engine


def test_fresh_database_upgrades_to_head(tmp_path):
    engine = _migrated(tmp_path)
    assert {"users", "alembic_version"} <= set(inspect(engine).get_table_names())
    assert database_setup.HEAD == "0002"
    with engine.connect() as conn:
        assert conn.exec_driver_sql("SELECT version_num FROM alembic_version").scalar() == database_setup.HEAD


def test_setup_is_idempotent(tmp_path):
    engine = _migrated(tmp_path)
    database_setup.setup(engine)  # a second start must not fail


def test_migration_matches_models(tmp_path):
    """The migrations create exactly the columns the models declare (catches a forgotten migration)."""
    inspector = inspect(_migrated(tmp_path))
    for table in models.Base.metadata.sorted_tables:
        assert {c["name"] for c in inspector.get_columns(table.name)} == set(table.columns.keys()), table.name


def test_constraints_are_named(tmp_path):
    """Named constraints, so later batch migrations on SQLite can drop or change them."""
    inspector = inspect(_migrated(tmp_path))
    for table in models.Base.metadata.sorted_tables:
        for unique in inspector.get_unique_constraints(table.name):
            assert unique["name"], table.name


def test_budget_columns_keep_plan_one_rows(tmp_path):
    """Upgrading a database from before the budget connection keeps its things and adds the three columns."""
    engine = create_engine(f"sqlite:///{tmp_path}/old.db")
    database_setup.run(engine, command.upgrade, "0001")
    with engine.begin() as conn:
        conn.exec_driver_sql(
            "INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at) "
            "VALUES (1, 1, 'Admin', 'admin', 'PARENT', 1, '2026-12-01 10:00:00')"
        )
        conn.exec_driver_sql(
            "INSERT INTO things (id, name, visibility, price_public, created_by, created_at, updated_at) "
            "VALUES ('t-1', 'Velo', 'ALL', 0, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00')"
        )
    database_setup.setup(engine)
    columns = {c["name"] for c in inspect(engine).get_columns("things")}
    assert {"budget_transaction_id", "budget_item_id", "budget_asset_id"} <= columns
    with engine.connect() as conn:
        row = conn.exec_driver_sql("SELECT name, budget_transaction_id FROM things").one()
    assert tuple(row) == ("Velo", None)
