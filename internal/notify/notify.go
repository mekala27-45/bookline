// Package notify builds confirmation and reminder payloads for
// bookings. Payloads start pending approval and cannot be dispatched
// until a named approver approves them. No network transport ships in
// this package; a Sender is supplied by the caller.
package notify

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
)

// Kind distinguishes confirmation from reminder payloads.
type Kind string

const (
	KindConfirmation Kind = "confirmation"
	KindReminder     Kind = "reminder"
)

// Status is the approval state of one payload.
type Status string

const (
	StatusPending  Status = "pending_approval"
	StatusApproved Status = "approved"
	StatusSent     Status = "sent"
)

// Payload is one message ready for review. Body is plain text so the
// same payload works for email and text message channels.
type Payload struct {
	ID         string
	Kind       Kind
	BookingID  string
	To         string
	Subject    string
	Body       string
	SendAfter  time.Time // reminder timing hint for a scheduler
	Status     Status
	ApprovedBy string
	ApprovedAt time.Time
	SentAt     time.Time
}

// Sender delivers one approved payload. Implementations own transport.
type Sender interface {
	Send(p Payload) error
}

// RecordingSender stores payloads instead of delivering them. The demo
// and tests use it to prove the approval gate without any network.
type RecordingSender struct {
	mu   sync.Mutex
	Sent []Payload
}

// Send records the payload.
func (r *RecordingSender) Send(p Payload) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Sent = append(r.Sent, p)
	return nil
}

var (
	ErrNotApproved    = errors.New("payload is not approved")
	ErrApproverNeeded = errors.New("a named approver is required")
	ErrPayloadMissing = errors.New("payload not found")
)

// Queue holds payloads awaiting approval.
type Queue struct {
	mu       sync.Mutex
	payloads map[string]*Payload
	order    []string
	seq      int
	now      func() time.Time
}

// NewQueue returns an empty queue.
func NewQueue() *Queue {
	return &Queue{payloads: map[string]*Payload{}, now: time.Now}
}

// SetClock overrides the clock for deterministic tests and demos.
func (q *Queue) SetClock(now func() time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

func whenText(b calendar.Booking) string {
	return fmt.Sprintf("%s at %s %s",
		b.Start.Format("Monday, January 2, 2006"),
		b.Start.Format("3:04 PM"),
		b.Start.Format("MST"))
}

// EnqueueForBooking creates a confirmation payload for immediate review
// and a reminder payload timed 24 hours before the appointment. Both
// start pending approval. Nothing is sent here.
func (q *Queue) EnqueueForBooking(b calendar.Booking) []Payload {
	q.mu.Lock()
	defer q.mu.Unlock()
	makeOne := func(kind Kind, subject, body string, sendAfter time.Time) Payload {
		q.seq++
		p := &Payload{
			ID:        fmt.Sprintf("NT-%04d", q.seq),
			Kind:      kind,
			BookingID: b.ID,
			To:        b.ContactChannel,
			Subject:   subject,
			Body:      body,
			SendAfter: sendAfter,
			Status:    StatusPending,
		}
		q.payloads[p.ID] = p
		q.order = append(q.order, p.ID)
		return *p
	}
	confirmation := makeOne(KindConfirmation,
		fmt.Sprintf("Appointment confirmed: %s on %s", b.ServiceName, b.Start.Format("January 2")),
		fmt.Sprintf("Hello %s, your %s is booked for %s. Booking reference %s. Reply to reschedule or cancel.",
			b.ContactName, strings.ToLower(b.ServiceName), whenText(b), b.ID),
		q.now())
	reminder := makeOne(KindReminder,
		fmt.Sprintf("Reminder: %s on %s", b.ServiceName, b.Start.Format("January 2")),
		fmt.Sprintf("Hello %s, a reminder that your %s is coming up on %s. Booking reference %s.",
			b.ContactName, strings.ToLower(b.ServiceName), whenText(b), b.ID),
		b.Start.Add(-24*time.Hour))
	return []Payload{confirmation, reminder}
}

// EnqueueCancellation creates a cancellation notice payload, also
// pending approval.
func (q *Queue) EnqueueCancellation(b calendar.Booking) Payload {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seq++
	p := &Payload{
		ID:        fmt.Sprintf("NT-%04d", q.seq),
		Kind:      KindConfirmation,
		BookingID: b.ID,
		To:        b.ContactChannel,
		Subject:   fmt.Sprintf("Appointment cancelled: %s on %s", b.ServiceName, b.Start.Format("January 2")),
		Body: fmt.Sprintf("Hello %s, your %s on %s has been cancelled. Booking reference %s.",
			b.ContactName, strings.ToLower(b.ServiceName), whenText(b), b.ID),
		SendAfter: q.now(),
		Status:    StatusPending,
	}
	q.payloads[p.ID] = p
	q.order = append(q.order, p.ID)
	return *p
}

// List returns payloads in creation order.
func (q *Queue) List() []Payload {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Payload, 0, len(q.order))
	for _, id := range q.order {
		out = append(out, *q.payloads[id])
	}
	return out
}

// Pending returns payloads still waiting for approval.
func (q *Queue) Pending() []Payload {
	var out []Payload
	for _, p := range q.List() {
		if p.Status == StatusPending {
			out = append(out, p)
		}
	}
	return out
}

// Approve marks one payload approved by a named approver. An empty
// approver is rejected so approval always has an owner.
func (q *Queue) Approve(id, approver string) (Payload, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if strings.TrimSpace(approver) == "" {
		return Payload{}, ErrApproverNeeded
	}
	p, ok := q.payloads[id]
	if !ok {
		return Payload{}, ErrPayloadMissing
	}
	if p.Status == StatusPending {
		p.Status = StatusApproved
		p.ApprovedBy = strings.TrimSpace(approver)
		p.ApprovedAt = q.now()
	}
	return *p, nil
}

// Dispatch sends one payload through the sender. Pending payloads are
// refused. This is the only send path in the package.
func (q *Queue) Dispatch(id string, sender Sender) (Payload, error) {
	q.mu.Lock()
	p, ok := q.payloads[id]
	if !ok {
		q.mu.Unlock()
		return Payload{}, ErrPayloadMissing
	}
	if p.Status == StatusPending {
		q.mu.Unlock()
		return Payload{}, ErrNotApproved
	}
	if p.Status == StatusSent {
		out := *p
		q.mu.Unlock()
		return out, nil
	}
	snapshot := *p
	q.mu.Unlock()

	if err := sender.Send(snapshot); err != nil {
		return Payload{}, err
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	p.Status = StatusSent
	p.SentAt = q.now()
	return *p, nil
}
