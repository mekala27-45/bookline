package calendar

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func testStore() *Store {
	s := NewStore(DefaultServices(), DefaultHours())
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	s.SetClock(func() time.Time { return now })
	return s
}

func at(day, hour, minute int) time.Time {
	loc, _ := time.LoadLocation("America/New_York")
	return time.Date(2026, 12, day, hour, minute, 0, 0, loc)
}

func req(start time.Time, key string) Request {
	return Request{
		ServiceID: "haircut", Start: start,
		ContactName: "Sam Lee", ContactChannel: "sam@example.com",
		IdempotencyKey: key,
	}
}

func TestBookAndConflict(t *testing.T) {
	s := testStore()
	b, replayed, err := s.Book(req(at(22, 14, 0), "k1"))
	if err != nil || replayed {
		t.Fatalf("book: %v replayed=%v", err, replayed)
	}
	if b.ID != "BK-0001" || b.End.Sub(b.Start) != 30*time.Minute {
		t.Fatalf("booking shape: %+v", b)
	}
	if _, _, err := s.Book(req(at(22, 14, 15), "k2")); !errors.Is(err, ErrConflict) {
		t.Fatalf("overlap should conflict, got %v", err)
	}
	// Back to back is allowed.
	if _, _, err := s.Book(req(at(22, 14, 30), "k3")); err != nil {
		t.Fatalf("adjacent slot: %v", err)
	}
	// A different service at the same time is a different calendar.
	other := req(at(22, 14, 0), "k4")
	other.ServiceID = "consultation"
	if _, _, err := s.Book(other); err != nil {
		t.Fatalf("other service same time: %v", err)
	}
}

func TestIdempotentReplayAndKeyReuse(t *testing.T) {
	s := testStore()
	first, _, err := s.Book(req(at(22, 14, 0), "same"))
	if err != nil {
		t.Fatal(err)
	}
	second, replayed, err := s.Book(req(at(22, 14, 0), "same"))
	if err != nil || !replayed || second.ID != first.ID {
		t.Fatalf("replay: %+v replayed=%v err=%v", second, replayed, err)
	}
	if s.Count() != 1 {
		t.Fatalf("replay wrote a second booking, count %d", s.Count())
	}
	if _, _, err := s.Book(req(at(22, 15, 0), "same")); !errors.Is(err, ErrKeyReuse) {
		t.Fatalf("key reuse with new slot should fail, got %v", err)
	}
	if _, _, err := s.Book(req(at(22, 16, 0), "")); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("missing key should fail, got %v", err)
	}
}

func TestHoursPastAndUnknown(t *testing.T) {
	s := testStore()
	if _, _, err := s.Book(req(at(22, 7, 0), "a")); !errors.Is(err, ErrOutsideHours) {
		t.Fatalf("early slot: %v", err)
	}
	if _, _, err := s.Book(req(at(27, 11, 0), "b")); !errors.Is(err, ErrOutsideHours) {
		t.Fatalf("sunday slot: %v", err)
	}
	if _, _, err := s.Book(req(at(21, 8, 0), "c")); !errors.Is(err, ErrPastTime) {
		t.Fatalf("past slot: %v", err)
	}
	bad := req(at(22, 10, 0), "d")
	bad.ServiceID = "massage"
	if _, _, err := s.Book(bad); !errors.Is(err, ErrUnknownService) {
		t.Fatalf("unknown service: %v", err)
	}
	// Saturday short hours: 1:30 PM haircut ends at close, allowed.
	if _, _, err := s.Book(req(at(26, 13, 30), "e")); err != nil {
		t.Fatalf("saturday edge slot: %v", err)
	}
	if _, _, err := s.Book(req(at(26, 13, 45), "f")); !errors.Is(err, ErrOutsideHours) {
		t.Fatalf("saturday overrun: %v", err)
	}
}

func TestRescheduleAndCancel(t *testing.T) {
	s := testStore()
	b, _, _ := s.Book(req(at(22, 10, 0), "k1"))
	if _, _, err := s.Book(req(at(22, 11, 0), "k2")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reschedule(b.ID, at(22, 11, 0)); !errors.Is(err, ErrConflict) {
		t.Fatalf("reschedule into conflict: %v", err)
	}
	moved, err := s.Reschedule(b.ID, at(23, 9, 0))
	if err != nil || moved.Start.Day() != 23 {
		t.Fatalf("reschedule: %+v %v", moved, err)
	}
	// The freed slot can be booked again.
	if _, _, err := s.Book(req(at(22, 10, 0), "k3")); err != nil {
		t.Fatalf("freed slot: %v", err)
	}
	cancelled, err := s.Cancel(b.ID)
	if err != nil || cancelled.Status != StatusCancelled {
		t.Fatalf("cancel: %+v %v", cancelled, err)
	}
	again, err := s.Cancel(b.ID)
	if err != nil || again.Status != StatusCancelled {
		t.Fatalf("second cancel should be a no-op: %+v %v", again, err)
	}
	if _, err := s.Reschedule(b.ID, at(24, 10, 0)); !errors.Is(err, ErrBookingCancelled) {
		t.Fatalf("reschedule cancelled: %v", err)
	}
	if _, err := s.Cancel("BK-9999"); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("cancel missing: %v", err)
	}
}

func TestAvailableAndAlternatives(t *testing.T) {
	s := testStore()
	if _, _, err := s.Book(req(at(22, 14, 0), "k1")); err != nil {
		t.Fatal(err)
	}
	open := s.Available("haircut", at(22, 0, 0), 30*time.Minute)
	for _, slot := range open {
		if slot.Hour() == 14 && slot.Minute() == 0 {
			t.Fatal("booked slot listed as available")
		}
	}
	if len(open) != 15 { // 16 half hour starts from 9 to 4:30, minus one booked
		t.Fatalf("open slots %d, want 15", len(open))
	}
	alts := s.NearestAlternatives("haircut", at(22, 14, 0), 2)
	if len(alts) != 2 || alts[0].Format("15:04") != "13:30" || alts[1].Format("15:04") != "14:30" {
		t.Fatalf("alternatives: %v", alts)
	}
	if got := s.Available("haircut", at(27, 0, 0), 30*time.Minute); len(got) != 0 {
		t.Fatalf("sunday should have no slots, got %v", got)
	}
}

func TestFindByContact(t *testing.T) {
	s := testStore()
	if _, _, err := s.Book(req(at(23, 10, 0), "k1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Book(req(at(22, 10, 0), "k2")); err != nil {
		t.Fatal(err)
	}
	found := s.FindByContact("SAM@example.com")
	if len(found) != 2 || found[0].Start.Day() != 22 {
		t.Fatalf("find by contact: %+v", found)
	}
}

func TestConcurrentBookingOneWinner(t *testing.T) {
	s := testStore()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, _, err := s.Book(req(at(22, 14, 0), string(rune('a'+n))))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		}
	}
	if wins != 1 || s.ActiveCount() != 1 {
		t.Fatalf("concurrent same slot wins %d active %d", wins, s.ActiveCount())
	}
}
