package matterwiki_test

import (
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func TestInstallable(t *testing.T) {
	files, err := matterwiki.Files()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := modulekit.Installable(files); err != nil {
		t.Fatalf("package/pending.yaml doesn't cover every refusal of the pinned core: %v", err)
	}
}

func TestCheckSource(t *testing.T) {
	if err := modulekit.CheckSource("."); err != nil {
		t.Fatal(err)
	}
}
