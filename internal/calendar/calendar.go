// Package calendar holds services, business hours, bookings, conflict
// checks, and idempotent booking writes for bookline.
package calendar

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Service is a bookable appointment type. Each service maps to one
// provider calendar, so two bookings for the same service cannot overlap.
type Service struct {
	ID       string
	Name     string
	Aliases  []string
	Duration time.Duration
}

// DefaultServices returns the built in service catalog.
func DefaultServices() []Service {
	return []Service{
		{ID: "haircut", Name: "Haircut", Aliases: []string{"haircut", "hair cut", "cut"}, Duration: 30 * time.Minute},
		{ID: "dental-cleaning", Name: "Dental cleaning", Aliases: []string{"dental cleaning", "cleaning", "dentist"}, Duration: 60 * time.Minute},
		{ID: "consultation", Name: "Consultation", Aliases: []string{"consultation", "consult"}, Duration: 45 * time.Minute},
		{ID: "physical-therapy", Name: "Physical therapy", Aliases: []string{"physical therapy", "therapy", "physio"}, Duration: 45 * time.Minute},
		{ID: "oil-change", Name: "Oil change", Aliases: []string{"oil change"}, Duration: 60 * time.Minute},
	}
}

// Hours describes opening hours for one weekday. A zero value with
// Closed set means no bookings that day.
type Hours struct {
	Open   int // minutes after midnight, local to the booking zone
	Close  int
	Closed bool
}

// DefaultHours returns weekday hours of 9 to 5, Saturday 10 to 2,
// and Sunday closed.
func DefaultHours() map[time.Weekday]Hours {
	h := map[time.Weekday]Hours{}
	for _, d := range []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday} {
		h[d] = Hours{Open: 9 * 60, Close: 17 * 60}
	}
	h[time.Saturday] = Hours{Open: 10 * 60, Close: 14 * 60}
	h[time.Sunday] = Hours{Closed: true}
	return h
}

// Status is the lifecycle state of a booking.
type Status string

const (
	StatusBooked    Status = "booked"
	StatusCancelled Status = "cancelled"
)

// Booking is one reserved appointment.
type Booking struct {
	ID             string
	ServiceID      string
	ServiceName    string
	Start          time.Time
	End            time.Time
	ContactName    string
	ContactChannel string // email address or phone number
	Status         Status
	IdempotencyKey string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Request is a booking write. IdempotencyKey is required so a retried
// confirmation cannot create a second booking.
type Request struct {
	ServiceID      string
	Start          time.Time
	ContactName    string
	ContactChannel string
	IdempotencyKey string
}

var (
	ErrUnknownService   = errors.New("unknown service")
	ErrOutsideHours     = errors.New("outside business hours")
	ErrConflict         = errors.New("time slot already booked")
	ErrPastTime         = errors.New("start time is in the past")
	ErrMissingKey       = errors.New("idempotency key is required")
	ErrKeyReuse         = errors.New("idempotency key reused with a different request")
	ErrBookingNotFound  = errors.New("booking not found")
	ErrBookingCancelled = errors.New("booking is cancelled")
	ErrMissingContact   = errors.New("contact name and channel are required")
)

// Store is a concurrency safe in memory calendar.
type Store struct {
	mu       sync.Mutex
	services map[string]Service
	order    []string
	hours    map[time.Weekday]Hours
	bookings map[string]*Booking
	byKey    map[string]string // idempotency key to booking ID
	finger   map[string]string // idempotency key to request fingerprint
	seq      int
	now      func() time.Time
}

// NewStore builds a store with the given catalog and hours.
func NewStore(services []Service, hours map[time.Weekday]Hours) *Store {
	s := &Store{
		services: map[string]Service{},
		hours:    hours,
		bookings: map[string]*Booking{},
		byKey:    map[string]string{},
		finger:   map[string]string{},
		now:      time.Now,
	}
	for _, svc := range services {
		s.services[svc.ID] = svc
		s.order = append(s.order, svc.ID)
	}
	return s
}

// SetClock overrides the clock. Tests and the demo use a fixed clock so
// past time checks stay deterministic.
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// Services returns the catalog in declaration order.
func (s *Store) Services() []Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Service, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.services[id])
	}
	return out
}

// Service looks up one service by ID.
func (s *Store) Service(id string) (Service, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	svc, ok := s.services[id]
	return svc, ok
}

func fingerprint(r Request) string {
	return strings.Join([]string{
		r.ServiceID,
		r.Start.UTC().Format(time.RFC3339),
		strings.ToLower(strings.TrimSpace(r.ContactName)),
		strings.ToLower(strings.TrimSpace(r.ContactChannel)),
	}, "|")
}

// validate checks hours, past time, and conflicts for a candidate slot.
// excludeID lets a reschedule ignore the booking being moved.
func (s *Store) validate(svc Service, start time.Time, excludeID string) error {
	if start.Before(s.now()) {
		return ErrPastTime
	}
	end := start.Add(svc.Duration)
	h, ok := s.hours[start.Weekday()]
	if !ok || h.Closed {
		return ErrOutsideHours
	}
	openMin := start.Hour()*60 + start.Minute()
	closeMin := end.Hour()*60 + end.Minute()
	if end.Day() != start.Day() {
		closeMin = 24 * 60
	}
	if openMin < h.Open || closeMin > h.Close {
		return ErrOutsideHours
	}
	for _, b := range s.bookings {
		if b.ID == excludeID || b.Status != StatusBooked || b.ServiceID != svc.ID {
			continue
		}
		if start.Before(b.End) && b.Start.Before(end) {
			return ErrConflict
		}
	}
	return nil
}

// Check reports whether a slot can be booked without writing anything.
func (s *Store) Check(serviceID string, start time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	svc, ok := s.services[serviceID]
	if !ok {
		return ErrUnknownService
	}
	return s.validate(svc, start, "")
}

// Book writes a booking. Replaying the same idempotency key with the
// same request returns the original booking and writes nothing new.
// Reusing the key with a different request is an error.
func (s *Store) Book(r Request) (Booking, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(r.IdempotencyKey) == "" {
		return Booking{}, false, ErrMissingKey
	}
	if strings.TrimSpace(r.ContactName) == "" || strings.TrimSpace(r.ContactChannel) == "" {
		return Booking{}, false, ErrMissingContact
	}
	fp := fingerprint(r)
	if id, seen := s.byKey[r.IdempotencyKey]; seen {
		if s.finger[r.IdempotencyKey] != fp {
			return Booking{}, false, ErrKeyReuse
		}
		return *s.bookings[id], true, nil
	}
	svc, ok := s.services[r.ServiceID]
	if !ok {
		return Booking{}, false, ErrUnknownService
	}
	if err := s.validate(svc, r.Start, ""); err != nil {
		return Booking{}, false, err
	}
	s.seq++
	b := &Booking{
		ID:             fmt.Sprintf("BK-%04d", s.seq),
		ServiceID:      svc.ID,
		ServiceName:    svc.Name,
		Start:          r.Start,
		End:            r.Start.Add(svc.Duration),
		ContactName:    strings.TrimSpace(r.ContactName),
		ContactChannel: strings.TrimSpace(r.ContactChannel),
		Status:         StatusBooked,
		IdempotencyKey: r.IdempotencyKey,
		CreatedAt:      s.now(),
		UpdatedAt:      s.now(),
	}
	s.bookings[b.ID] = b
	s.byKey[r.IdempotencyKey] = b.ID
	s.finger[r.IdempotencyKey] = fp
	return *b, false, nil
}

// Get returns one booking by ID.
func (s *Store) Get(id string) (Booking, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bookings[strings.ToUpper(strings.TrimSpace(id))]
	if !ok {
		return Booking{}, false
	}
	return *b, true
}

// FindByContact returns active bookings for a contact channel, earliest
// first. Matching is case insensitive.
func (s *Store) FindByContact(channel string) []Booking {
	s.mu.Lock()
	defer s.mu.Unlock()
	channel = strings.ToLower(strings.TrimSpace(channel))
	var out []Booking
	for _, b := range s.bookings {
		if b.Status == StatusBooked && strings.ToLower(b.ContactChannel) == channel {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

// Reschedule moves a booking to a new start time after the same hours
// and conflict checks used for a fresh booking.
func (s *Store) Reschedule(id string, start time.Time) (Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bookings[strings.ToUpper(strings.TrimSpace(id))]
	if !ok {
		return Booking{}, ErrBookingNotFound
	}
	if b.Status == StatusCancelled {
		return Booking{}, ErrBookingCancelled
	}
	svc := s.services[b.ServiceID]
	if err := s.validate(svc, start, b.ID); err != nil {
		return Booking{}, err
	}
	b.Start = start
	b.End = start.Add(svc.Duration)
	b.UpdatedAt = s.now()
	return *b, nil
}

// Cancel marks a booking cancelled and frees the slot. Cancelling an
// already cancelled booking returns it unchanged.
func (s *Store) Cancel(id string) (Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bookings[strings.ToUpper(strings.TrimSpace(id))]
	if !ok {
		return Booking{}, ErrBookingNotFound
	}
	if b.Status != StatusCancelled {
		b.Status = StatusCancelled
		b.UpdatedAt = s.now()
	}
	return *b, nil
}

// Available returns open start times for a service on the day containing
// day, stepping by step minutes from opening time.
func (s *Store) Available(serviceID string, day time.Time, step time.Duration) []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	svc, ok := s.services[serviceID]
	if !ok {
		return nil
	}
	h, ok := s.hours[day.Weekday()]
	if !ok || h.Closed {
		return nil
	}
	if step <= 0 {
		step = 30 * time.Minute
	}
	loc := day.Location()
	cursor := time.Date(day.Year(), day.Month(), day.Day(), h.Open/60, h.Open%60, 0, 0, loc)
	latest := time.Date(day.Year(), day.Month(), day.Day(), h.Close/60, h.Close%60, 0, 0, loc).Add(-svc.Duration)
	var out []time.Time
	for !cursor.After(latest) {
		if s.validate(svc, cursor, "") == nil {
			out = append(out, cursor)
		}
		cursor = cursor.Add(step)
	}
	return out
}

// NearestAlternatives returns up to n open start times on the same day,
// ordered by distance from the requested start.
func (s *Store) NearestAlternatives(serviceID string, start time.Time, n int) []time.Time {
	open := s.Available(serviceID, start, 30*time.Minute)
	sort.Slice(open, func(i, j int) bool {
		di := open[i].Sub(start)
		if di < 0 {
			di = -di
		}
		dj := open[j].Sub(start)
		if dj < 0 {
			dj = -dj
		}
		if di == dj {
			return open[i].Before(open[j])
		}
		return di < dj
	})
	if len(open) > n {
		open = open[:n]
	}
	sort.Slice(open, func(i, j int) bool { return open[i].Before(open[j]) })
	return open
}

// Count returns the number of bookings ever written, including
// cancelled ones. Idempotent replays do not increase the count.
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bookings)
}

// ActiveCount returns the number of bookings still in booked status.
func (s *Store) ActiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.bookings {
		if b.Status == StatusBooked {
			n++
		}
	}
	return n
}

// HoursText renders opening hours for prompts and documentation.
func (s *Store) HoursText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := []string{}
	for _, d := range []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday} {
		h := s.hours[d]
		if h.Closed {
			parts = append(parts, fmt.Sprintf("%s closed", d.String()[:3]))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s to %s", d.String()[:3], clockText(h.Open), clockText(h.Close)))
	}
	return strings.Join(parts, ", ")
}

func clockText(minutes int) string {
	h, m := minutes/60, minutes%60
	suffix := "AM"
	if h >= 12 {
		suffix = "PM"
	}
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	if m == 0 {
		return fmt.Sprintf("%d %s", h12, suffix)
	}
	return fmt.Sprintf("%d:%02d %s", h12, m, suffix)
}
