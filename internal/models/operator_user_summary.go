package models

import "time"

type OperatorUserSummary struct {
	ID                  uint
	DisplayName         string
	Email               string
	Role                string
	OnboardingCompleted bool
	CreatedAt           time.Time
	// Timezone is the owner's persisted IANA zone name, empty until the
	// browser captures it or `users set-timezone` writes it.
	Timezone string
}
