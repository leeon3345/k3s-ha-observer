-- TASK-015 schema (ADR-007 D1, D2, D3-3, U3).
--
-- Every time is UTC timestamptz. Three clocks are kept apart (ADR-007 D1):
--   observed_at   when the evidence behind a judgment was observed
--   received_at   when the Hub made the judgment (the engine's Step time)
--   committed_at  when the database recorded it (the database clock)
-- committed_at - received_at is the storage delay V-L L1 measures.
--
-- The files are applied once, in order, by migrate(); there is no down
-- migration (TASK-015 Scope 1).

-- One row per Hub process. last_committed_at is what the next Hub reads at
-- start to say how long the observation gap was (ADR-007 D5).
CREATE TABLE hub_instances (
    hub_instance_id   text        PRIMARY KEY,
    started_at        timestamptz NOT NULL,
    last_committed_at timestamptz NOT NULL
);

-- The current state of one target, and the unit a transition locks
-- (SELECT ... FOR UPDATE in sorted (kind, target) order, ADR-007 D3-3).
-- kind is the event kind: agent or service for a state transition, an
-- incident kind (availability, node, ...) for an incident. state is the empty
-- string until the first transition is applied.
CREATE TABLE targets_state (
    kind            text        NOT NULL,
    target          text        NOT NULL,
    state           text        NOT NULL DEFAULT '',
    since           timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    committed_at    timestamptz NOT NULL,
    hub_instance_id text        NOT NULL,
    PRIMARY KEY (kind, target)
);

-- K3. The evidence is bounded to 2 KiB by the writer; truncated says it was cut.
CREATE TABLE incidents (
    incident_id       text        PRIMARY KEY,
    kind              text        NOT NULL,
    target            text        NOT NULL,
    open              boolean     NOT NULL,
    severity          text        NOT NULL DEFAULT '',
    max_severity      text        NOT NULL DEFAULT '',
    class             text        NOT NULL DEFAULT '',
    opened_at         timestamptz NOT NULL,
    first_signal_at   timestamptz,
    recovered_at      timestamptz,
    closed_at         timestamptz,
    recurrence        boolean     NOT NULL DEFAULT false,
    previous_id       text        NOT NULL DEFAULT '',
    node_incident_id  text        NOT NULL DEFAULT '',
    affected_services jsonb       NOT NULL DEFAULT '[]',
    dependency_of     jsonb       NOT NULL DEFAULT '[]',
    severity_changes  jsonb       NOT NULL DEFAULT '[]',
    evidence          jsonb       NOT NULL DEFAULT '{}',
    truncated         boolean     NOT NULL DEFAULT false,
    observed_at       timestamptz,
    received_at       timestamptz NOT NULL,
    committed_at      timestamptz NOT NULL,
    hub_instance_id   text        NOT NULL
);
CREATE INDEX incidents_open_idx ON incidents (open) WHERE open;
CREATE INDEX incidents_closed_at_idx ON incidents (closed_at);
CREATE INDEX incidents_opened_at_idx ON incidents (opened_at);

-- One row per incident step. (incident_id, transition_seq) is the key that
-- makes a retried write harmless: the writer numbers the steps before the
-- first attempt, so every attempt carries the same number.
CREATE TABLE incident_transitions (
    incident_id     text        NOT NULL REFERENCES incidents (incident_id) ON DELETE CASCADE,
    transition_seq  integer     NOT NULL,
    type            text        NOT NULL,
    from_state      text        NOT NULL DEFAULT '',
    to_state        text        NOT NULL DEFAULT '',
    reason          text        NOT NULL DEFAULT '',
    detail          text        NOT NULL DEFAULT '',
    observed_at     timestamptz,
    received_at     timestamptz NOT NULL,
    committed_at    timestamptz NOT NULL,
    hub_instance_id text        NOT NULL,
    PRIMARY KEY (incident_id, transition_seq)
);

-- K4: target state transitions and observer events (Hub start, storage state,
-- Agent restarts, ...). (hub_instance_id, event_seq) is unique for the same
-- reason as above.
CREATE TABLE observer_events (
    hub_instance_id text        NOT NULL,
    event_seq       bigint      NOT NULL,
    type            text        NOT NULL,
    kind            text        NOT NULL DEFAULT '',
    target          text        NOT NULL DEFAULT '',
    from_state      text        NOT NULL DEFAULT '',
    to_state        text        NOT NULL DEFAULT '',
    reason          text        NOT NULL DEFAULT '',
    detail          text        NOT NULL DEFAULT '',
    received_at     timestamptz NOT NULL,
    committed_at    timestamptz NOT NULL,
    PRIMARY KEY (hub_instance_id, event_seq)
);
CREATE INDEX observer_events_received_idx ON observer_events (received_at);
