package acceptance

import (
	"crypto/ed25519"
	"database/sql"
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// discoveryFixture is a signed test-only module that publishes discovery.exhibits and
// discovery.privilege_log views, the privilege log in the shape Discovery publishes
// (togavsu-discovery package/togavsu-module.yaml and migrations/0002_views.sql). It never ships with matter-wiki.
const discoveryManifest = `id: discovery
name: Discovery fixture
version: "1.0.0"
author: Chariton Media
license: Same as Togavsu
price: Free
container:
  image: ghcr.io/charitonmedia/togavsu-discovery-fixture
  digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
  port: 8080
permissions:
  - scope: matters:read
    reason: Fixture.
data:
  views:
    - name: exhibits
      record: file
      key: file_id
      columns:
        - name: exhibit_number
    - name: privilege_log
      record: matter
      key: matter_id
      columns:
        - name: entry_id
        - name: file_id
        - name: description
        - name: basis
        - name: date_of_communication
        - name: authors
        - name: recipients
        - name: exhibit_number
        - name: question_id
        - name: set_id
`

const discoveryMigration = `
CREATE TABLE exhibit_rows (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  exhibit_number TEXT NOT NULL
);
CREATE TABLE privilege_entries (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  description TEXT NOT NULL DEFAULT '',
  basis TEXT NOT NULL DEFAULT '',
  date_of_communication DATE NULL,
  authors TEXT NOT NULL DEFAULT '',
  recipients TEXT NOT NULL DEFAULT '',
  exhibit_number TEXT NOT NULL DEFAULT '',
  question_id TEXT NULL,
  set_id TEXT NULL
);
CREATE VIEW exhibits AS SELECT file_id, exhibit_number FROM exhibit_rows;
CREATE VIEW privilege_log AS SELECT id AS entry_id, matter_id, file_id, description, basis,
  date_of_communication, authors, recipients, exhibit_number, question_id, set_id FROM privilege_entries;
`

func (k *kit) installDiscovery() {
	k.t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	files := map[string][]byte{
		"togavsu-module.yaml":         []byte(discoveryManifest),
		"migrations/0001_fixture.sql": []byte(discoveryMigration),
	}
	signed, err := modulekit.Build(priv, files)
	if err != nil {
		k.t.Fatal(err)
	}
	k.Handle("discovery", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	k.TrustKey("Discovery fixture key", pub)
	k.Install(signed)
	k.ApproveAll("discovery")
}

func (k *kit) discoveryDB() *sql.DB {
	k.t.Helper()
	return k.ModuleDB("discovery")
}

func (k *kit) setExhibit(fileID, number string) {
	k.t.Helper()
	db := k.discoveryDB()
	if _, err := db.Exec(`INSERT INTO exhibit_rows (file_id, exhibit_number) VALUES ($1,$2)
ON CONFLICT (file_id) DO UPDATE SET exhibit_number = EXCLUDED.exhibit_number`, fileID, number); err != nil {
		k.t.Fatal(err)
	}
}

// logPrivilege adds a privilege log entry on the matter for a file or, with fileID "", for
// a question. id names the entry so a test can remove it.
func (k *kit) logPrivilege(id, matterID, fileID, questionID string) {
	k.t.Helper()
	if _, err := k.discoveryDB().Exec(`INSERT INTO privilege_entries (id, matter_id, file_id, question_id, description, basis)
VALUES ($1,$2,NULLIF($3,''),NULLIF($4,''),'Synthetic entry','attorney-client')`, id, matterID, fileID, questionID); err != nil {
		k.t.Fatal(err)
	}
}

func (k *kit) removePrivilege(id string) {
	k.t.Helper()
	if _, err := k.discoveryDB().Exec(`DELETE FROM privilege_entries WHERE id = $1`, id); err != nil {
		k.t.Fatal(err)
	}
}
