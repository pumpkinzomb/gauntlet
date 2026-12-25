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
// "replay" means the effect was reproduced by the server. "clean-room" means that
// a separate model session reported it reproduced and the server saw its request
// (db/clean_room.go). The others rest on captured traffic the model chose.
const (
	ConfirmationQuote      = "quote"
	ConfirmationReplay     = "replay"
	ConfirmationCORSHeader = "cors-header"
	ConfirmationCleanRoom  = "clean-room"
)

// ValidConfirmationMethod reports whether s is a known confirmation method.
func ValidConfirmationMethod(s string) bool {
	switch s {
	case ConfirmationQuote, ConfirmationReplay, ConfirmationCORSHeader, ConfirmationCleanRoom:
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
	written, err := d.setFindingVerification(findingID, nil, status, poe, note, method)
	if err == nil && !written {
		return ErrFindingNotFound
	}
	return err
}

// SetFindingVerificationAt is SetFindingVerification for a state computed from
// one evidence version: it writes nothing and reports false when the finding is
// no longer at it.
func (d *DB) SetFindingVerificationAt(findingID, evidenceVersion int64, status string, poe int, note, method string) (bool, error) {
	return d.setFindingVerification(findingID, &evidenceVersion, status, poe, note, method)
}

func (d *DB) setFindingVerification(findingID int64, evidenceVersion *int64, status string, poe int, note, method string) (bool, error) {
	if !ValidVerificationStatus(status) {
		return false, fmt.Errorf("invalid verification status %q", status)
	}
	if poe < 0 || poe > 4 {
		return false, fmt.Errorf("invalid POE level %d (want 0-4)", poe)
	}
	if !ValidConfirmationMethod(method) {
		return false, fmt.Errorf("invalid confirmation method %q", method)
	}
	res, err := d.Exec(`UPDATE findings SET verification_status=$2, poe_level=$3, verification_note=$4, confirmation_method=$5
		WHERE id=$1 AND ($6::bigint IS NULL OR evidence_version=$6)`,
		findingID, status, poe, note, method, evidenceVersion)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
