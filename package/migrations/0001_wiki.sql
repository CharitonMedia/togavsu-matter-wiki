-- Per-matter wiki tables. Every file link is a core file id with ON DELETE RESTRICT.
-- Times are timestamptz per the batch 2 shared rules.

CREATE TABLE documents_built (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  rendition_id TEXT NOT NULL DEFAULT '',
  rendition_sha256 TEXT NOT NULL DEFAULT '',
  file_version_id TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'building', 'built', 'failed')),
  error TEXT NOT NULL DEFAULT '',
  built_at TIMESTAMPTZ NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX documents_built_matter_idx ON documents_built (matter_id);

CREATE TABLE layer1_text (
  id TEXT PRIMARY KEY,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  page INTEGER NOT NULL CHECK (page >= 1),
  text TEXT NOT NULL,
  UNIQUE (file_id, page)
);

CREATE TABLE facts (
  id TEXT PRIMARY KEY,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  page INTEGER NOT NULL CHECK (page >= 1),
  declarant TEXT NOT NULL,
  text TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('assertion', 'report', 'reported')),
  privileged BOOLEAN NOT NULL DEFAULT false,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX facts_matter_idx ON facts (matter_id);
CREATE INDEX facts_file_idx ON facts (file_id);

CREATE TABLE derivations (
  id TEXT PRIMARY KEY,
  from_fact_id TEXT NOT NULL REFERENCES facts (id) ON DELETE CASCADE,
  to_fact_id TEXT NOT NULL REFERENCES facts (id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('reported_speech')),
  UNIQUE (from_fact_id, to_fact_id, kind)
);

CREATE TABLE pages (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  slug TEXT NOT NULL,
  title TEXT NOT NULL,
  UNIQUE (matter_id, slug)
);

CREATE TABLE page_facts (
  page_id TEXT NOT NULL REFERENCES pages (id) ON DELETE CASCADE,
  fact_id TEXT NOT NULL REFERENCES facts (id) ON DELETE CASCADE,
  position INTEGER NOT NULL CHECK (position >= 0),
  PRIMARY KEY (page_id, fact_id)
);

CREATE TABLE overlays (
  id TEXT PRIMARY KEY,
  fact_id TEXT NOT NULL REFERENCES facts (id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('relevance')),
  score INTEGER NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  UNIQUE (fact_id, kind)
);

CREATE TABLE runs (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  trigger TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('running', 'built', 'failed')),
  started_at TIMESTAMPTZ NOT NULL,
  finished_at TIMESTAMPTZ NULL,
  error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX runs_file_idx ON runs (file_id);
CREATE INDEX runs_matter_idx ON runs (matter_id);

CREATE TABLE received_events (
  event_id TEXT PRIMARY KEY,
  action TEXT NOT NULL,
  record_id TEXT NOT NULL,
  received_at TIMESTAMPTZ NOT NULL
);
