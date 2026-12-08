-- Exports the module wrote on a matter. The wiki never builds from its own export:
-- Doc Tender makes a Markdown copy of the export like any file, and building it would
-- file the wiki's facts again as facts of a new document.
CREATE TABLE exports (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  created_by TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX exports_matter_idx ON exports (matter_id);
