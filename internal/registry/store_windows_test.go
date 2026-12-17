// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"oras.land/oras-go/v2/content"
)

// TestRepairOpenBlob models a reader holding the damaged manifest during repair.
func TestRepairOpenBlob(t *testing.T) {
	store := Store(t.TempDir())
	data := []byte("valid")
	desc := content.NewDescriptorFromBytes(ConfigType, data)

	if err := store.Save(&desc, data); err != nil {
		t.Fatal(err)
	}

	path := store.BlobPath(&desc)
	if err := os.WriteFile(path, []byte("wrong"), 0o600); err != nil {
		t.Fatal(err)
	}

	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	closed := make(chan error, 1)

	time.AfterFunc(50*time.Millisecond, func() { closed <- reader.Close() })

	err = store.Save(&desc, data)

	if closeErr := <-closed; closeErr != nil {
		t.Fatal(closeErr)
	}

	if err != nil {
		t.Fatal(err)
	}

	if !store.Verified(&desc) {
		t.Fatal("damaged blob was not replaced")
	}
}

// TestRepairBlobRollback keeps the original file if the staged blob disappears.
func TestRepairBlobRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blob")

	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := repairBlob(filepath.Join(dir, "missing"), path); err == nil {
		t.Fatal("repair succeeded without a staged blob")
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatalf("restore blob: got %q, err %v", data, err)
	}
}
