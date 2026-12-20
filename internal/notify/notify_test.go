package notify

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
)

func booking() calendar.Booking {
	loc, _ := time.LoadLocation("America/New_York")
	start := time.Date(2026, 12, 22, 14, 0, 0, 0, loc)
	return calendar.Booking{
		ID: "BK-0001", ServiceID: "haircut", ServiceName: "Haircut",
		Start: start, End: start.Add(30 * time.Minute),
		ContactName: "Sam Lee", ContactChannel: "sam@example.com",
		Status: calendar.StatusBooked,
	}
}

func TestPayloadsPendingAndApprovalGate(t *testing.T) {
	q := NewQueue()
	payloads := q.EnqueueForBooking(booking())
	if len(payloads) != 2 {
		t.Fatalf("payloads %d", len(payloads))
	}
	confirmation, reminder := payloads[0], payloads[1]
	if confirmation.Status != StatusPending || reminder.Status != StatusPending {
		t.Fatalf("statuses %s %s", confirmation.Status, reminder.Status)
	}
	if !reminder.SendAfter.Equal(booking().Start.Add(-24 * time.Hour)) {
		t.Fatalf("reminder timing %v", reminder.SendAfter)
	}
	if !strings.Contains(confirmation.Body, "BK-0001") {
		t.Fatalf("confirmation body %s", confirmation.Body)
	}

	sender := &RecordingSender{}
	if _, err := q.Dispatch(confirmation.ID, sender); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("dispatch before approval: %v", err)
	}
	if len(sender.Sent) != 0 {
		t.Fatal("payload sent without approval")
	}
	if _, err := q.Approve(confirmation.ID, " "); !errors.Is(err, ErrApproverNeeded) {
		t.Fatalf("empty approver: %v", err)
	}
	approved, err := q.Approve(confirmation.ID, "front desk")
	if err != nil || approved.Status != StatusApproved || approved.ApprovedBy != "front desk" {
		t.Fatalf("approve %+v %v", approved, err)
	}
	sent, err := q.Dispatch(confirmation.ID, sender)
	if err != nil || sent.Status != StatusSent || len(sender.Sent) != 1 {
		t.Fatalf("dispatch %+v %v sent %d", sent, err, len(sender.Sent))
	}
	// Dispatching again is a no-op, not a second send.
	if _, err := q.Dispatch(confirmation.ID, sender); err != nil || len(sender.Sent) != 1 {
		t.Fatalf("second dispatch sent again: %v %d", err, len(sender.Sent))
	}
	if len(q.Pending()) != 1 {
		t.Fatalf("reminder should still be pending, pending %d", len(q.Pending()))
	}
}

func TestCancellationPayload(t *testing.T) {
	q := NewQueue()
	p := q.EnqueueCancellation(booking())
	if p.Status != StatusPending || !strings.Contains(p.Subject, "cancelled") {
		t.Fatalf("cancellation payload %+v", p)
	}
	if _, err := q.Dispatch("NT-9999", &RecordingSender{}); !errors.Is(err, ErrPayloadMissing) {
		t.Fatalf("missing payload: %v", err)
	}
}
