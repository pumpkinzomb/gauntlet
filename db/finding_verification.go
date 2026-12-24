package db

import (
	"fmt"
)

// Machine-checked verification state of a finding (S1). Kept apart from
// findings.status, which is the human disposition. Values are validated here
// (server-side), not by a CHECK constraint, like the other findings columns.
const (
	VerificationVerified      = "verified"
	VerificationUnverified    = "unverified"
	VerificationBlocked       = "blocked"
	VerificationNotAssessed   = "not_assessed"
	VerificationFalsePositive = "false_positive"
)

// How the verification state was reached (findings.confirmation_method). Only
// "replay" means the effect was reproduced by the server; the others rest on
// captured traffic the model chose.
const (
	ConfirmationQuote      = "quote"
	ConfirmationReplay     = "replay"
	ConfirmationCORSHeader = "cors-header"
)

// ValidConfirmationMethod reports whether s is a known confirmation method.
func ValidConfirmationMethod(s string) bool {
	switch s {
	case ConfirmationQuote, ConfirmationReplay, ConfirmationCORSHeader:
		return true
	}
	return false
}

// ValidVerificationStatus reports whether s is a known verification state.
func ValidVerificationStatus(s string) bool {
	switch s {
	case VerificationVerified, VerificationUnverified, VerificationBlocked,
		VerificationNotAssessed, VerificationFalsePositive:
		return true
	}
	return false
}

// SetFindingVerification records the verification state, POE level, note and
// confirmation method on the standalone findings row. It does not touch status,
// report or evidence.
func (d *DB) SetFindingVerification(findingID int64, status string, poe int, note, method string) error {
	if !ValidVerificationStatus(status) {
		return fmt.Errorf("invalid verification status %q", status)
	}
	if poe < 0 || poe > 4 {
		return fmt.Errorf("invalid POE level %d (want 0-4)", poe)
	}
	if !ValidConfirmationMethod(method) {
		return fmt.Errorf("invalid confirmation method %q", method)
	}
	res, err := d.Exec(`UPDATE findings SET verification_status=$2, poe_level=$3, verification_note=$4, confirmation_method=$5 WHERE id=$1`,
		findingID, status, poe, note, method)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrFindingNotFound
	}
	return nil
}
