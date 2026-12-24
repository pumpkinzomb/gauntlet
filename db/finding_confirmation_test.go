package db

import (
	"encoding/json"
	"testing"
)

const confirmationMigration = "0051_finding_confirmation_method.sql"

// Findings written before the column existed, in a live database or an older
// task archive, read as quote.
func TestFindingConfirmationMethodBackfill(t *testing.T) {
	d, err := openWithMigrations(scratchDSN(t, "confirmation_method"), migrationsBefore(t, confirmationMigration))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// schema.sql already declares the column; drop it to stand in for an older database.
	if _, err := d.Exec(`ALTER TABLE findings DROP COLUMN confirmation_method;
INSERT INTO findings(vulnclass) VALUES('ssti')`); err != nil {
		t.Fatal(err)
	}
	if err := d.execEmbeddedMigration(confirmationMigration); err != nil {
		t.Fatal(err)
	}
	var method string
	if err := d.QueryRow(`SELECT confirmation_method FROM findings`).Scan(&method); err != nil || method != ConfirmationQuote {
		t.Fatalf("method=%q err=%v", method, err)
	}
	var id int64
	if err := d.QueryRow(`SELECT id FROM findings`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := d.SetFindingVerification(id, VerificationVerified, 3, "", "guess"); err == nil {
		t.Fatal("unknown confirmation method accepted")
	}
	if err := d.SetFindingVerification(id, VerificationVerified, 3, "", ConfirmationReplay); err != nil {
		t.Fatal(err)
	}

	restored, err := fillArchiveDefaults("findings", json.RawMessage(`[{"id":1}]`))
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(restored, &rows); err != nil || rows[0]["confirmation_method"] != ConfirmationQuote {
		t.Fatalf("archive default: %s %v", restored, err)
	}
}
