package server

import "github.com/Autumn-27/artex/db"

// The display-status taxonomy lives in the db package (db.ResolveDisplayStatus /
// db.DisplayEndReason) so the live DTO projection and the cold archive snapshot
// share one derivation. These package-local aliases keep the server call sites
// terse and are the only names server code references.

const (
	DisplayCreated         = db.DisplayCreated
	DisplayQueued          = db.DisplayQueued
	DisplayRunning         = db.DisplayRunning
	DisplayPaused          = db.DisplayPaused
	DisplayDone            = db.DisplayDone
	DisplayFailed          = db.DisplayFailed
	DisplayDeadlineTimeout = db.DisplayDeadlineTimeout
	DisplayBudgetExhausted = db.DisplayBudgetExhausted
	DisplayCancelled       = db.DisplayCancelled
	DisplayUnknown         = db.DisplayUnknown
)

func resolveDisplayStatus(status, endReason string) string {
	return db.ResolveDisplayStatus(status, endReason)
}

func displayEndReason(status, endReason string) string {
	return db.DisplayEndReason(status, endReason)
}
