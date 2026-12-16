// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package netintel

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestDatasetFilenameCannotEscapeDataDir(t *testing.T) {
	parent := t.TempDir()
	dataDir := filepath.Join(parent, "netintel")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideName := "outside.csv"
	if err := os.WriteFile(filepath.Join(parent, outsideName), []byte("asn,name\nAS64500,Outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	manifest := &Manifest{Datasets: map[string]ManifestEntry{
		"bgptools_asns": {Filename: "../" + outsideName},
	}}
	idx := loadBGPToolsIndexIncremental(dataDir, manifest, nil).index
	defer idx.release()
	if _, ok := idx.lookupASNMeta(64500); ok {
		t.Fatal("loaded dataset outside configured directory")
	}
}

func TestIsDatasetFilename(t *testing.T) {
	for _, name := range []string{"dataset.csv", "data-set.jsonl.gz"} {
		if !isDatasetFilename(name) {
			t.Errorf("expected %q to be accepted", name)
		}
	}
	for _, name := range []string{"", ".", "..", "../dataset.csv", "/tmp/dataset.csv", `nested\\dataset.csv`} {
		if isDatasetFilename(name) {
			t.Errorf("expected %q to be rejected", name)
		}
	}
}
