package notification

import (
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Type is what a notification is about. The frontend has the Thai text of
// each one.
type Type string

const (
	TypeEventCancelled       Type = "EVENT_CANCELLED"
	TypeEventRestored        Type = "EVENT_RESTORED"
	TypeAvailabilityReminder Type = "AVAILABILITY_REMINDER"
	TypeScheduleUpdate       Type = "SCHEDULE_UPDATE"
	TypeScheduleIssues       Type = "SCHEDULE_ISSUES" // management team
	TypeScheduleFailed       Type = "SCHEDULE_FAILED" // management team
)

// EventRef is the event as it is now, not as it was when the message was
// sent. Members cannot open a cancelled event, so the frontend needs to know.
type EventRef struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	Cancelled bool      `json:"cancelled"`
}

type Notification struct {
	ID        uuid.UUID   `json:"id"`
	Type      Type        `json:"type"`
	Event     *EventRef   `json:"event"`      // null for messages about a whole week
	WeekStart *event.Date `json:"week_start"` // a Monday; null for messages about an event only
	CreatedAt time.Time   `json:"created_at"`
	ReadAt    *time.Time  `json:"read_at"` // null = unread
}

// Page is part of a member's inbox, newest first.
type Page struct {
	Notifications []Notification `json:"notifications"`
	UnreadCount   int            `json:"unread_count"` // in the whole inbox
	NextBefore    *uuid.UUID     `json:"next_before"`  // ?before= of the next page; null = no more
}

// Unread answers the badge, and every change of what is read.
type Unread struct {
	UnreadCount int `json:"unread_count"`
}
