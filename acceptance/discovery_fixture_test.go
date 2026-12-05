package acceptance

import (
	"crypto/ed25519"
	"database/sql"
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// discoveryFixture is a signed test-only module that publishes discovery.exhibits and
// discovery.privilege_log views. It never ships with matter-wiki.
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
      record: file
      key: file_id
      columns:
        - name: privileged
`

const discoveryMigration = `
CREATE TABLE exhibit_rows (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  exhibit_number TEXT NOT NULL
);
CREATE TABLE privilege_rows (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  privileged BOOLEAN NOT NULL DEFAULT false
);
CREATE VIEW exhibits AS SELECT file_id, exhibit_number FROM exhibit_rows;
CREATE VIEW privilege_log AS SELECT file_id, privileged FROM privilege_rows;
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

func (k *kit) setPrivilege(fileID string, privileged bool) {
	k.t.Helper()
	db := k.discoveryDB()
	if _, err := db.Exec(`INSERT INTO privilege_rows (file_id, privileged) VALUES ($1,$2)
ON CONFLICT (file_id) DO UPDATE SET privileged = EXCLUDED.privileged`, fileID, privileged); err != nil {
		k.t.Fatal(err)
	}
}
