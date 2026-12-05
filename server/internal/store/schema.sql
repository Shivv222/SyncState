-- StateSync schema. Applied idempotently at server start.

CREATE TABLE IF NOT EXISTS events (
  user_id     TEXT        NOT NULL,
  seq         BIGINT      NOT NULL,          -- per-user server order
  id          TEXT        NOT NULL,          -- op id (dedupe key)
  device_id   TEXT        NOT NULL,
  hlc_ts      TEXT        NOT NULL,
  tier        TEXT        NOT NULL,          -- ephemeral | workflow | document | critical | action | system
  kind        TEXT        NOT NULL,
  path        TEXT        NOT NULL,
  op          JSONB       NOT NULL,
  status      TEXT        NOT NULL,          -- applied | rejected | conflict
  result      JSONB       NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, seq),
  UNIQUE (user_id, id)
);

CREATE TABLE IF NOT EXISTS snapshots (
  user_id     TEXT        NOT NULL,
  version     BIGINT      NOT NULL,          -- seq of the last event included
  state       JSONB       NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, version)
);

CREATE TABLE IF NOT EXISTS devices (
  id             TEXT PRIMARY KEY,
  user_id        TEXT        NOT NULL,
  label          TEXT        NOT NULL DEFAULT '',
  last_seen_seq  BIGINT      NOT NULL DEFAULT 0,
  online         BOOLEAN     NOT NULL DEFAULT false,
  last_seen_at   TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS action_ledger (
  idempotency_key TEXT PRIMARY KEY,
  user_id         TEXT        NOT NULL,
  device_id       TEXT        NOT NULL,
  action          TEXT        NOT NULL,      -- dispatch | notify_driver
  trip_id         TEXT        NOT NULL,
  status          TEXT        NOT NULL,      -- pending | confirmed | failed
  result          JSONB,
  error           TEXT        NOT NULL DEFAULT '',
  attempts        INT         NOT NULL DEFAULT 1,
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS acl (
  user_id  TEXT PRIMARY KEY,
  role     TEXT NOT NULL                     -- viewer | planner | dispatcher
);
