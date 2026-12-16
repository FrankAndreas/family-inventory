-- The schema at version 0002, as the former Alembic migrations left it: existing databases have exactly this.
CREATE TABLE alembic_version (
	version_num VARCHAR(32) NOT NULL, 
	CONSTRAINT alembic_version_pkc PRIMARY KEY (version_num)
);
CREATE TABLE attachments (
	id VARCHAR(36) NOT NULL, 
	thing_id VARCHAR(36) NOT NULL, 
	kind VARCHAR(8) NOT NULL, 
	filename VARCHAR(200) NOT NULL, 
	content_type VARCHAR(100) NOT NULL, 
	size INTEGER NOT NULL, 
	has_thumbnail BOOLEAN DEFAULT 0 NOT NULL, 
	uploaded_by INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	deleted_at DATETIME, 
	CONSTRAINT pk_attachments PRIMARY KEY (id), 
	CONSTRAINT fk_attachments_thing_id_things FOREIGN KEY(thing_id) REFERENCES things (id) ON DELETE CASCADE, 
	CONSTRAINT fk_attachments_uploaded_by_users FOREIGN KEY(uploaded_by) REFERENCES users (id)
);
CREATE TABLE thing_fields (
	id INTEGER NOT NULL, 
	thing_id VARCHAR(36) NOT NULL, 
	position INTEGER NOT NULL, 
	label VARCHAR(60) NOT NULL, 
	value VARCHAR(500) NOT NULL, 
	CONSTRAINT pk_thing_fields PRIMARY KEY (id), 
	CONSTRAINT fk_thing_fields_thing_id_things FOREIGN KEY(thing_id) REFERENCES things (id) ON DELETE CASCADE
);
CREATE TABLE things (
	id VARCHAR(36) NOT NULL, 
	name VARCHAR(200) NOT NULL, 
	manufacturer VARCHAR(200), 
	model VARCHAR(200), 
	shop VARCHAR(200), 
	location VARCHAR(200), 
	notes TEXT, 
	owner_id INTEGER, 
	visibility VARCHAR(7) NOT NULL, 
	purchase_date DATE, 
	price_cents INTEGER, 
	price_entered_by INTEGER, 
	price_public BOOLEAN DEFAULT 0 NOT NULL, 
	warranty_until DATE, 
	disposed_on DATE, 
	cover_id VARCHAR(36), 
	created_by INTEGER NOT NULL, 
	created_at DATETIME NOT NULL, 
	updated_at DATETIME NOT NULL, 
	deleted_at DATETIME, budget_transaction_id VARCHAR(36), budget_item_id VARCHAR(36), budget_asset_id VARCHAR(36), 
	CONSTRAINT pk_things PRIMARY KEY (id), 
	CONSTRAINT fk_things_owner_id_users FOREIGN KEY(owner_id) REFERENCES users (id), 
	CONSTRAINT fk_things_price_entered_by_users FOREIGN KEY(price_entered_by) REFERENCES users (id), 
	CONSTRAINT fk_things_created_by_users FOREIGN KEY(created_by) REFERENCES users (id)
);
CREATE TABLE users (
	id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT, 
	hub_id INTEGER NOT NULL, 
	name VARCHAR(50) NOT NULL, 
	name_key VARCHAR(50) NOT NULL, 
	role VARCHAR(6) NOT NULL, 
	language VARCHAR(2), 
	theme VARCHAR(20), 
	is_active BOOLEAN DEFAULT 1 NOT NULL, 
	created_at DATETIME NOT NULL, 
	CONSTRAINT uq_users_hub_id UNIQUE (hub_id), 
	CONSTRAINT uq_users_name_key UNIQUE (name_key)
);
CREATE INDEX ix_attachments_thing_id ON attachments (thing_id);
CREATE INDEX ix_thing_fields_thing_id ON thing_fields (thing_id);
CREATE INDEX ix_things_budget_asset_id ON things (budget_asset_id);
CREATE INDEX ix_things_budget_transaction_id ON things (budget_transaction_id);
