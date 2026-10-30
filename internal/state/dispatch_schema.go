package state

// dispatchTable is the bounded schema-9 addition. Dispatch APIs remain disabled
// until migration/recovery and durable ownership semantics are qualified.
const dispatchTable = `CREATE TABLE agent_dispatches (
 execution_id TEXT PRIMARY KEY NOT NULL CHECK(length(execution_id)=32 AND execution_id NOT GLOB '*[^a-f0-9]*'),
 job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE RESTRICT,
 policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
 identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT,
 owner_epoch TEXT NOT NULL CHECK(length(owner_epoch)=32 AND owner_epoch NOT GLOB '*[^a-f0-9]*'),
 last_sequence INTEGER NOT NULL DEFAULT 0 CHECK(last_sequence BETWEEN 0 AND 9223372036854775807),
 observation_hash TEXT NOT NULL DEFAULT '' CHECK(length(observation_hash) IN (0,64) AND observation_hash NOT GLOB '*[^a-f0-9]*'),
 observation_json TEXT NOT NULL DEFAULT '' CHECK(length(CAST(observation_json AS BLOB))<=4096),
 CHECK((last_sequence=0 AND observation_hash='' AND observation_json='') OR (last_sequence>0 AND length(observation_hash)=64 AND length(observation_json)>0))
) STRICT`
