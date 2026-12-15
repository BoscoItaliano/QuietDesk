-- Only aggregate counts, bucketed by UTC day of receipt. No individual
-- events, accounts, devices, IP addresses, timestamps or arbitrary messages.
CREATE TABLE client_incident_counts (
    day INTEGER NOT NULL,
    platform TEXT NOT NULL,
    version TEXT NOT NULL,
    build INTEGER NOT NULL,
    arch TEXT NOT NULL,
    role TEXT NOT NULL,
    stage TEXT NOT NULL,
    kind TEXT NOT NULL,
    reason TEXT NOT NULL,
    site INTEGER NOT NULL,
    occurrences INTEGER NOT NULL CHECK (occurrences>0),
    PRIMARY KEY (day,platform,version,build,arch,role,stage,kind,reason,site)
) WITHOUT ROWID;
