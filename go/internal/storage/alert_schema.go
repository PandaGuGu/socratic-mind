package storage

// 危机告警的两张表，与 Java 版 schema-cbt.sql 的 crisis_alert / crisis_alert_delivery 对应。
//
// 分开的理由与 cbt_session / cbt_turn 相同：告警是状态，投递是尝试。
// 合并成一张表，重试会把上一次的失败覆盖掉，事后说不清"到底试过几次"。
// (session_id, kind) 唯一是幂等的落点——不靠应用层"先查后插"。
const alertSchemaSQLite = `
CREATE TABLE IF NOT EXISTS crisis_alert (
  id          TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL,
  user_id     TEXT,
  account_id  TEXT,
  kind        TEXT NOT NULL,
  rule        TEXT,
  reason      TEXT,
  status      TEXT NOT NULL,
  acked_by    TEXT,
  acked_at    INTEGER,
  created_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_crisis_alert_session_kind ON crisis_alert (session_id, kind);
CREATE INDEX IF NOT EXISTS idx_crisis_alert_open ON crisis_alert (status, created_at DESC);

CREATE TABLE IF NOT EXISTS crisis_alert_delivery (
  id            TEXT PRIMARY KEY,
  alert_id      TEXT NOT NULL,
  channel       TEXT NOT NULL,
  target_key    TEXT NOT NULL,
  target_masked TEXT,
  trigger_kind  TEXT NOT NULL,
  status        TEXT NOT NULL,
  attempts      INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_crisis_delivery_key
  ON crisis_alert_delivery (alert_id, channel, target_key, trigger_kind);
CREATE INDEX IF NOT EXISTS idx_crisis_delivery_alert ON crisis_alert_delivery (alert_id);
`

// pgAlertSchema 是同一批表的 PostgreSQL 版。
const pgAlertSchema = `
CREATE TABLE IF NOT EXISTS crisis_alert (
  id          TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL,
  user_id     TEXT,
  account_id  TEXT,
  kind        TEXT NOT NULL,
  rule        TEXT,
  reason      TEXT,
  status      TEXT NOT NULL,
  acked_by    TEXT,
  acked_at    BIGINT,
  created_at  BIGINT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_crisis_alert_session_kind ON crisis_alert (session_id, kind);
CREATE INDEX IF NOT EXISTS idx_crisis_alert_open ON crisis_alert (status, created_at DESC);

CREATE TABLE IF NOT EXISTS crisis_alert_delivery (
  id            TEXT PRIMARY KEY,
  alert_id      TEXT NOT NULL,
  channel       TEXT NOT NULL,
  target_key    TEXT NOT NULL,
  target_masked TEXT,
  trigger_kind  TEXT NOT NULL,
  status        TEXT NOT NULL,
  attempts      INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT,
  created_at    BIGINT NOT NULL,
  updated_at    BIGINT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_crisis_delivery_key
  ON crisis_alert_delivery (alert_id, channel, target_key, trigger_kind);
CREATE INDEX IF NOT EXISTS idx_crisis_delivery_alert ON crisis_alert_delivery (alert_id);
`
