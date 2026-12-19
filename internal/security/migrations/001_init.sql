CREATE TABLE security_events (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, event_id TEXT UNIQUE NOT NULL,
 observed_ms INTEGER NOT NULL, ingested_ms INTEGER NOT NULL, kind TEXT NOT NULL,
 session_ref TEXT, peer_ip TEXT, target TEXT, outcome TEXT, data TEXT NOT NULL
);
CREATE INDEX by_actor ON security_events(session_ref,observed_ms);
CREATE INDEX by_kind_peer ON security_events(kind,peer_ip,observed_ms);
CREATE INDEX by_time ON security_events(observed_ms,seq);

CREATE TABLE security_alerts (
 id TEXT PRIMARY KEY, group_key TEXT, rule_id TEXT, rule_version INTEGER, severity TEXT, status TEXT,
 target TEXT, reason TEXT, first_ms INTEGER, last_ms INTEGER, hit_count INTEGER, revision INTEGER, closed_ms INTEGER
);
CREATE INDEX by_group ON security_alerts(group_key,last_ms);
CREATE INDEX by_status ON security_alerts(status,severity,last_ms);
CREATE TABLE alert_events (
 alert_id TEXT REFERENCES security_alerts(id) ON DELETE CASCADE, source TEXT, event_id TEXT, role TEXT,
 observed_ms INTEGER, country TEXT, summary TEXT, PRIMARY KEY(alert_id,source,event_id)
);
CREATE INDEX by_country ON alert_events(country,observed_ms);
CREATE INDEX by_evidence ON alert_events(event_id);
CREATE TABLE alert_history (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, alert_id TEXT REFERENCES security_alerts(id) ON DELETE CASCADE,
 action TEXT, actor_ref TEXT, at_ms INTEGER, from_status TEXT, to_status TEXT, note TEXT, request_id TEXT UNIQUE,
 revision INTEGER, rule_id TEXT, rule_version INTEGER
);
CREATE INDEX by_alert ON alert_history(alert_id,seq);
CREATE TABLE detection_rules (rule_id TEXT, version INTEGER, params TEXT, effective_ms INTEGER, PRIMARY KEY(rule_id,version));
CREATE TABLE consumer_state (source TEXT PRIMARY KEY, stream_id TEXT,last_seq INTEGER,updated_ms INTEGER);
CREATE TABLE rule_state (key TEXT PRIMARY KEY, expires_ms INTEGER, data TEXT);
CREATE INDEX state_expiry ON rule_state(expires_ms);
CREATE TABLE device_inventory (device_ref TEXT PRIMARY KEY, first_seen INTEGER,last_seen INTEGER,label TEXT);
CREATE TABLE security_stats_hourly (hour_utc INTEGER,metric TEXT,dimension TEXT,value INTEGER,coverage INTEGER,
 PRIMARY KEY(hour_utc,metric,dimension));
CREATE TABLE samples (kind TEXT,device TEXT,slot INTEGER,total INTEGER,failed INTEGER,coverage INTEGER,PRIMARY KEY(kind,device,slot));
CREATE INDEX by_slot ON samples(slot);
PRAGMA user_version=1;
