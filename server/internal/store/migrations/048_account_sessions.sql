CREATE TABLE account_sessions (
    id INTEGER PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    viewer_device TEXT NOT NULL,
    host_device TEXT NOT NULL,
    route TEXT NOT NULL,
    result TEXT NOT NULL CHECK (result IN ('ok','failed','denied')),
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL,
    viewer_started_at INTEGER,
    viewer_ended_at INTEGER,
    host_started_at INTEGER,
    host_ended_at INTEGER,
    received_at INTEGER NOT NULL,
    CHECK (ended_at >= started_at),
    CHECK (viewer_started_at IS NOT NULL OR host_started_at IS NOT NULL)
);
CREATE INDEX account_sessions_pair ON account_sessions(account_id, viewer_device, host_device, started_at);
CREATE INDEX account_sessions_account ON account_sessions(account_id, started_at);
CREATE INDEX account_sessions_started ON account_sessions(started_at);
CREATE INDEX account_sessions_ended ON account_sessions(ended_at);

CREATE TEMP TABLE account_session_audit AS
SELECT id, at, actor_id AS reporter, target AS peer, detail_json AS detail
FROM audit WHERE action='session.report' AND actor_kind='device' AND typeof(at)='integer' AND at>0 AND json_valid(detail_json);

-- Declared integer columns let the pairing below search the start times through an index.
CREATE TEMP TABLE account_session_reports (
    id INTEGER PRIMARY KEY, at INTEGER NOT NULL, account TEXT NOT NULL, reporter TEXT NOT NULL, peer TEXT NOT NULL,
    role TEXT NOT NULL, route TEXT NOT NULL, result TEXT NOT NULL, raw_start INTEGER NOT NULL, raw_end INTEGER NOT NULL,
    s INTEGER NOT NULL, e INTEGER NOT NULL
);
INSERT INTO account_session_reports
SELECT id, at, account, reporter, peer, role, route, result, raw_start, raw_end,
       max(1, raw_start - max(0, raw_end - at)) AS s, min(raw_end, at) AS e
FROM (
    SELECT b.id, b.at, d.account_id AS account, b.reporter, b.peer,
           json_extract(b.detail,'$.role') AS role, json_extract(b.detail,'$.route') AS route,
           json_extract(b.detail,'$.result') AS result,
           json_extract(b.detail,'$.startedAt') AS raw_start, json_extract(b.detail,'$.endedAt') AS raw_end,
           row_number() OVER (PARTITION BY d.account_id, b.reporter, b.peer, json_extract(b.detail,'$.role'),
                              json_extract(b.detail,'$.startedAt') ORDER BY b.id) AS copy
    FROM account_session_audit b
    JOIN devices d ON d.uuid=b.reporter
    JOIN devices p ON p.uuid=b.peer AND p.account_id=d.account_id
    WHERE b.reporter<>b.peer AND json_extract(b.detail,'$.mode')='account'
      AND json_extract(b.detail,'$.role') IN ('viewer','host')
      AND json_extract(b.detail,'$.result') IN ('ok','failed','denied')
      AND json_type(b.detail,'$.route')='text' AND length(json_extract(b.detail,'$.route')) BETWEEN 1 AND 64
      AND json_type(b.detail,'$.startedAt')='integer' AND json_type(b.detail,'$.endedAt')='integer'
      AND typeof(json_extract(b.detail,'$.startedAt'))='integer' AND typeof(json_extract(b.detail,'$.endedAt'))='integer'
      AND json_extract(b.detail,'$.startedAt')>0
      AND json_extract(b.detail,'$.endedAt')>=json_extract(b.detail,'$.startedAt')
) WHERE copy=1 AND min(raw_end, at) >= max(1, raw_start - max(0, raw_end - at));

CREATE INDEX temp.account_session_reports_host ON account_session_reports(account, reporter, peer, s, id) WHERE role='host';

INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,
    viewer_started_at,viewer_ended_at,received_at)
SELECT account,reporter,peer,route,result,s,e,raw_start,raw_end,at FROM account_session_reports WHERE role='viewer' ORDER BY id;

-- Connections between one pair of devices follow one another, so the host report of a connection is one of
-- the two whose start is next to the viewer's. Looking at just those keeps large histories linear.
UPDATE account_sessions SET host_started_at=h.raw_start, host_ended_at=h.raw_end, received_at=min(received_at,h.at)
FROM (
    SELECT session, CASE
        WHEN next_id IS NOT NULL AND next_s<=ended_at+120 AND (prev_id IS NULL OR prev_e<started_at-120
            OR next_s-started_at<started_at-prev_s OR (next_s-started_at=started_at-prev_s AND next_id<prev_id)) THEN next_id
        WHEN prev_id IS NOT NULL AND prev_e>=started_at-120 THEN prev_id
    END AS host
    FROM (
        SELECT v.id AS session, v.started_at, v.ended_at, n.id AS next_id, n.s AS next_s, p.id AS prev_id, p.s AS prev_s, p.e AS prev_e
        FROM account_sessions v
        LEFT JOIN account_session_reports n ON n.id=(SELECT h.id FROM account_session_reports h
            WHERE h.role='host' AND h.account=v.account_id AND h.reporter=v.host_device AND h.peer=v.viewer_device
              AND h.s>=v.started_at ORDER BY h.s, h.id LIMIT 1)
        LEFT JOIN account_session_reports p ON p.id=(SELECT h.id FROM account_session_reports h
            WHERE h.role='host' AND h.account=v.account_id AND h.reporter=v.host_device AND h.peer=v.viewer_device
              AND h.s<v.started_at ORDER BY h.s DESC, h.id DESC LIMIT 1)
    )
) m JOIN account_session_reports h ON h.id=m.host
WHERE m.session=account_sessions.id;

-- A host report stands alone when neither neighbouring viewer record overlaps it.
INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,
    host_started_at,host_ended_at,received_at)
SELECT h.account,h.peer,h.reporter,h.route,h.result,h.s,h.e,h.raw_start,h.raw_end,h.at
FROM account_session_reports h WHERE h.role='host'
  AND NOT EXISTS (SELECT 1 FROM (SELECT v.started_at FROM account_sessions v
        WHERE v.account_id=h.account AND v.viewer_device=h.peer AND v.host_device=h.reporter AND v.viewer_started_at IS NOT NULL
          AND v.started_at>=h.s ORDER BY v.started_at LIMIT 1) WHERE started_at<=h.e+120)
  AND NOT EXISTS (SELECT 1 FROM (SELECT v.ended_at FROM account_sessions v
        WHERE v.account_id=h.account AND v.viewer_device=h.peer AND v.host_device=h.reporter AND v.viewer_started_at IS NOT NULL
          AND v.started_at<h.s ORDER BY v.started_at DESC LIMIT 1) WHERE ended_at>=h.s-120)
ORDER BY h.id;

DROP TABLE account_session_reports;
DROP TABLE account_session_audit;
