package migrations

import "crypto/sha256"

type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum [32]byte
}

func All() []Migration {
	definitions := []Migration{
		{Version: 1, Name: "identity_and_authorization", SQL: identitySQL},
		{Version: 2, Name: "requests_and_resources", SQL: requestSQL},
		{Version: 3, Name: "events_jobs_and_audit", SQL: operationsSQL},
	}
	for index := range definitions {
		definitions[index].Checksum = sha256.Sum256([]byte(definitions[index].SQL))
	}
	return definitions
}

const identitySQL = `
CREATE TABLE users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('guardian','caregiver','dispatcher','attendant','maintainer')),
    display_name TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    created_at TEXT NOT NULL
);
CREATE INDEX users_role_active_idx ON users(role, active);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    last_seen_at TEXT NOT NULL
);
CREATE INDEX sessions_user_active_idx ON sessions(user_id, expires_at, revoked_at);

CREATE TABLE subjects (
    id TEXT PRIMARY KEY,
    external_ref TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    sensitivity TEXT NOT NULL DEFAULT 'standard' CHECK (sensitivity IN ('standard','protected')),
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    created_at TEXT NOT NULL
);

CREATE TABLE authorizations (
    id TEXT PRIMARY KEY,
    subject_id TEXT NOT NULL REFERENCES subjects(id) ON DELETE RESTRICT,
    granted_by TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    scope_json TEXT NOT NULL,
    zones_json TEXT NOT NULL,
    valid_from TEXT NOT NULL,
    valid_until TEXT NOT NULL,
    revoked_at TEXT,
    reason TEXT NOT NULL,
    created_at TEXT NOT NULL,
    CHECK (valid_until > valid_from)
);
CREATE INDEX authorizations_subject_time_idx ON authorizations(subject_id, valid_from, valid_until);
`

const requestSQL = `
CREATE TABLE restricted_zones (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    requires_escort INTEGER NOT NULL DEFAULT 0 CHECK (requires_escort IN (0,1)),
    minimum_risk_level TEXT NOT NULL DEFAULT 'low' CHECK (minimum_risk_level IN ('low','medium','high')),
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1))
);

CREATE TABLE devices (
    id TEXT PRIMARY KEY,
    label TEXT NOT NULL UNIQUE,
    capabilities_json TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('online','offline','charging','assigned','maintenance')),
    battery_percent INTEGER NOT NULL CHECK (battery_percent BETWEEN 0 AND 100),
    current_zone TEXT NOT NULL REFERENCES restricted_zones(id) ON DELETE RESTRICT,
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    last_seen_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX devices_status_battery_idx ON devices(status, battery_percent);

CREATE TABLE charging_slots (
    id TEXT PRIMARY KEY,
    zone_id TEXT NOT NULL REFERENCES restricted_zones(id) ON DELETE RESTRICT,
    device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    available INTEGER NOT NULL DEFAULT 1 CHECK (available IN (0,1)),
    UNIQUE(zone_id, id)
);
CREATE UNIQUE INDEX charging_slots_device_unique ON charging_slots(device_id) WHERE device_id IS NOT NULL;

CREATE TABLE service_requests (
    id TEXT PRIMARY KEY,
    subject_id TEXT NOT NULL REFERENCES subjects(id) ON DELETE RESTRICT,
    created_by TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    authorization_id TEXT NOT NULL REFERENCES authorizations(id) ON DELETE RESTRICT,
    kind TEXT NOT NULL CHECK (kind IN ('companion','guidance','delivery','inspection')),
    status TEXT NOT NULL CHECK (status IN ('authorized','risk_assessed','queued','assigned','arrived','executing','handover','completed','reviewed','cancelled','archived')),
    priority INTEGER NOT NULL CHECK (priority IN (10,50,100)),
    risk TEXT NOT NULL CHECK (risk IN ('pending','low','medium','high')),
    origin_zone TEXT NOT NULL REFERENCES restricted_zones(id) ON DELETE RESTRICT,
    destination_zone TEXT NOT NULL REFERENCES restricted_zones(id) ON DELETE RESTRICT,
    window_start TEXT NOT NULL,
    window_end TEXT NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    cancelled_at TEXT,
    CHECK (window_end > window_start)
);
CREATE INDEX requests_queue_idx ON service_requests(status, priority DESC, window_start ASC);
CREATE INDEX requests_subject_idx ON service_requests(subject_id, created_at DESC);

CREATE TABLE assignments (
    id TEXT PRIMARY KEY,
    request_id TEXT NOT NULL REFERENCES service_requests(id) ON DELETE RESTRICT,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE RESTRICT,
    assigned_by TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    window_start TEXT NOT NULL,
    window_end TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TEXT NOT NULL,
    released_at TEXT,
    CHECK (window_end > window_start)
);
CREATE UNIQUE INDEX assignments_active_request_unique ON assignments(request_id) WHERE active = 1;
CREATE INDEX assignments_device_window_idx ON assignments(device_id, active, window_start, window_end);
`

const operationsSQL = `
CREATE TABLE request_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id TEXT NOT NULL REFERENCES service_requests(id) ON DELETE RESTRICT,
    actor_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    from_status TEXT NOT NULL,
    to_status TEXT NOT NULL,
    reason TEXT NOT NULL,
    request_id_header TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX request_events_request_idx ON request_events(request_id, id);

CREATE TABLE idempotency_keys (
    actor_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    http_method TEXT NOT NULL,
    path TEXT NOT NULL,
    key TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    response_code INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    PRIMARY KEY(actor_id, http_method, path, key)
);
CREATE INDEX idempotency_expiry_idx ON idempotency_keys(expires_at);

CREATE TABLE background_jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK (kind IN ('notify','reschedule','compensate','human_escalate')),
    aggregate_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    payload TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','leased','succeeded','dead')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 5 CHECK (max_attempts > 0),
    available_at TEXT NOT NULL,
    lease_owner TEXT NOT NULL DEFAULT '',
    lease_until TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX background_jobs_ready_idx ON background_jobs(status, available_at, lease_until);

CREATE TABLE audits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_id TEXT NOT NULL,
    actor_role TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT NOT NULL,
    action TEXT NOT NULL,
    result TEXT NOT NULL,
    request_id TEXT NOT NULL,
    metadata TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX audits_object_idx ON audits(object_type, object_id, created_at DESC);
CREATE INDEX audits_actor_idx ON audits(actor_id, created_at DESC);

CREATE TABLE route_blocks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    zone_id TEXT NOT NULL REFERENCES restricted_zones(id) ON DELETE CASCADE,
    reason TEXT NOT NULL,
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TEXT NOT NULL,
    CHECK (ends_at > starts_at)
);
CREATE INDEX route_blocks_zone_time_idx ON route_blocks(zone_id, starts_at, ends_at);
`
