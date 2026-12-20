package dialogue

import (
	"strings"
	"testing"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
	"github.com/mekala27-45/bookline/internal/notify"
)

func setup() (*Session, *calendar.Store, *notify.Queue) {
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	store := calendar.NewStore(calendar.DefaultServices(), calendar.DefaultHours())
	store.SetClock(func() time.Time { return now })
	queue := notify.NewQueue()
	queue.SetClock(func() time.Time { return now })
	session := NewSession(Config{
		Store: store, Queue: queue,
		Now:       func() time.Time { return now },
		SessionID: "test",
	})
	return session, store, queue
}

func TestHappyPathBooking(t *testing.T) {
	s, store, queue := setup()
	r := s.Turn("Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com")
	if r.State != StateConfirmBooking {
		t.Fatalf("state %s reply %s", r.State, r.Text)
	}
	r = s.Turn("yes")
	if r.State != StateDone || r.Booking == nil || r.Booking.ID != "BK-0001" {
		t.Fatalf("done reply %+v", r)
	}
	if store.ActiveCount() != 1 {
		t.Fatalf("active %d", store.ActiveCount())
	}
	if len(queue.Pending()) != 2 {
		t.Fatalf("confirmation and reminder should be pending, got %d", len(queue.Pending()))
	}
}

func TestAmbiguousTimeAsksBeforeBooking(t *testing.T) {
	s, store, _ := setup()
	r := s.Turn("Book a haircut tomorrow at 2. My name is Sam Lee, email sam@example.com, Eastern")
	if r.State != StateConfirmMeridiem {
		t.Fatalf("state %s reply %s", r.State, r.Text)
	}
	if store.Count() != 0 {
		t.Fatal("booking written before ambiguity resolved")
	}
	r = s.Turn("PM")
	if r.State != StateConfirmBooking {
		t.Fatalf("after PM state %s reply %s", r.State, r.Text)
	}
	r = s.Turn("yes")
	if r.Booking == nil || r.Booking.Start.Hour() != 14 {
		t.Fatalf("booking %+v", r.Booking)
	}
}

func TestTimezoneConfirmationGate(t *testing.T) {
	s, store, _ := setup()
	r := s.Turn("Book a haircut tomorrow at 2 PM. My name is Sam Lee, email sam@example.com")
	if r.State != StateConfirmTimezone {
		t.Fatalf("state %s reply %s", r.State, r.Text)
	}
	r = s.Turn("no")
	if r.State != StateConfirmTimezone || store.Count() != 0 {
		t.Fatalf("deny should keep asking, state %s", r.State)
	}
	r = s.Turn("Pacific")
	if r.State != StateConfirmBooking {
		t.Fatalf("after zone switch state %s reply %s", r.State, r.Text)
	}
	r = s.Turn("yes")
	if r.Booking == nil || r.Booking.Start.Location().String() != "America/Los_Angeles" {
		t.Fatalf("booking zone %+v", r.Booking)
	}
}

func TestCorrectionRecovery(t *testing.T) {
	s, _, _ := setup()
	s.Turn("Book a consultation tomorrow at 10 AM Eastern. My name is Alex Kim, email alex@example.com")
	r := s.Turn("actually make it 11 AM instead")
	if r.State != StateConfirmBooking || !strings.Contains(r.Text, "11:00 AM") {
		t.Fatalf("correction reply %s", r.Text)
	}
	r = s.Turn("no wait, Thursday instead")
	if !strings.Contains(r.Text, "Thursday, December 24") {
		t.Fatalf("date correction reply %s", r.Text)
	}
	r = s.Turn("yes")
	if r.Booking == nil || r.Booking.Start.Day() != 24 || r.Booking.Start.Hour() != 11 {
		t.Fatalf("corrected booking %+v", r.Booking)
	}
}

func TestConflictRecoveryKeepsOtherSlots(t *testing.T) {
	s, store, _ := setup()
	loc, _ := time.LoadLocation("America/New_York")
	_, _, err := store.Book(calendar.Request{
		ServiceID:   "haircut",
		Start:       time.Date(2026, 12, 22, 14, 0, 0, 0, loc),
		ContactName: "Other", ContactChannel: "other@example.com",
		IdempotencyKey: "seed",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := s.Turn("Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com")
	if !strings.Contains(r.Text, "already booked") || !strings.Contains(r.Text, "2:30 PM") {
		t.Fatalf("conflict reply %s", r.Text)
	}
	if s.Slots()["name"] != "Sam Lee" || s.Slots()["date"] != "2026-12-22" {
		t.Fatalf("slots lost after conflict: %v", s.Slots())
	}
	r = s.Turn("2:30 PM")
	if r.State != StateConfirmBooking {
		t.Fatalf("recovery state %s reply %s", r.State, r.Text)
	}
}

func TestRepeatedYesDoesNotDoubleBook(t *testing.T) {
	s, store, _ := setup()
	s.Turn("Book a haircut tomorrow at 3 PM Eastern. My name is Sam Lee, email sam@example.com")
	s.Turn("yes")
	r := s.Turn("yes")
	if store.Count() != 1 {
		t.Fatalf("writes %d, want 1", store.Count())
	}
	if !strings.Contains(r.Text, "already set") {
		t.Fatalf("replay reply %s", r.Text)
	}
}

func TestRescheduleAndCancelFlows(t *testing.T) {
	s, store, _ := setup()
	s.Turn("Book a consultation tomorrow at 10 AM Eastern. My name is Alex Kim, email alex@example.com")
	s.Turn("yes")

	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	move := NewSession(Config{Store: store, Now: func() time.Time { return now }, SessionID: "move"})
	r := move.Turn("Reschedule BK-0001 to Thursday at 3 PM Eastern")
	if r.State != StateConfirmBooking {
		t.Fatalf("reschedule state %s reply %s", r.State, r.Text)
	}
	r = move.Turn("yes")
	if r.State != StateDone || r.Booking.Start.Day() != 24 {
		t.Fatalf("moved %+v", r.Booking)
	}
	if store.ActiveCount() != 1 {
		t.Fatalf("reschedule duplicated booking, active %d", store.ActiveCount())
	}

	cancel := NewSession(Config{Store: store, Now: func() time.Time { return now }, SessionID: "cancel"})
	r = cancel.Turn("Cancel my appointment, email alex@example.com")
	if r.State != StateConfirmCancel {
		t.Fatalf("cancel state %s reply %s", r.State, r.Text)
	}
	r = cancel.Turn("yes")
	if r.State != StateCancelled || store.ActiveCount() != 0 {
		t.Fatalf("cancelled state %s active %d", r.State, store.ActiveCount())
	}
}

func TestUnknownAndMissingBookingRecovery(t *testing.T) {
	s, _, _ := setup()
	r := s.Turn("hello there")
	if r.State != StateStart && !strings.Contains(r.Text, "book, reschedule, or cancel") {
		t.Fatalf("unknown reply %s", r.Text)
	}
	r = s.Turn("Cancel booking BK-9999")
	if !strings.Contains(r.Text, "cannot find") {
		t.Fatalf("missing booking reply %s", r.Text)
	}
}

func TestTranscriptRedaction(t *testing.T) {
	s, _, _ := setup()
	s.Turn("Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com, phone 201-555-0142")
	for _, turn := range s.Transcript() {
		if strings.Contains(turn.Text, "sam@example.com") || strings.Contains(turn.Text, "201-555-0142") {
			t.Fatalf("transcript leaked contact detail: %s", turn.Text)
		}
	}
	if got := Redact("reach sam@example.com or 201-555-0142"); got != "reach [email] or [phone]" {
		t.Fatalf("redact %q", got)
	}
}

func TestDenyAtConfirmationKeepsSlots(t *testing.T) {
	s, store, _ := setup()
	s.Turn("Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com")
	r := s.Turn("no")
	if r.State != StateCollecting || store.Count() != 0 {
		t.Fatalf("deny state %s writes %d", r.State, store.Count())
	}
	r = s.Turn("actually 4 PM instead")
	if r.State != StateConfirmBooking {
		t.Fatalf("after deny correction state %s reply %s", r.State, r.Text)
	}
}

func TestBareSlotAnswerKeepsRescheduleIntent(t *testing.T) {
	s, store, _ := setup()
	s.Turn("Book a consultation tomorrow at 10 AM Eastern. My name is Alex Kim, email alex@example.com")
	s.Turn("yes")
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	move := NewSession(Config{Store: store, Now: func() time.Time { return now }, SessionID: "move2"})
	move.Turn("I need to reschedule booking BK-0001")
	r := move.Turn("Thursday at 3 PM Eastern")
	if r.State != StateConfirmBooking || !strings.Contains(r.Text, "Move booking") {
		t.Fatalf("bare slot answer switched intent: state %s reply %s", r.State, r.Text)
	}
	r = move.Turn("yes")
	if store.Count() != 1 || r.Booking == nil || r.Booking.ID != "BK-0001" {
		t.Fatalf("reschedule wrote a new booking: count %d booking %+v", store.Count(), r.Booking)
	}
}
