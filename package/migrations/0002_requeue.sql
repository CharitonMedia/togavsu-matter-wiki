-- Durable mid-build requeue flag. Survives restarts and is set/cleared under the
-- per-file advisory lock so a version that arrives while building is never dropped.
ALTER TABLE documents_built
  ADD COLUMN requeue BOOLEAN NOT NULL DEFAULT false;
