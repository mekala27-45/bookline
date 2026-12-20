package parse

import (
	"testing"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
)

func now() time.Time {
	loc, _ := time.LoadLocation("America/New_York")
	return time.Date(2026, 12, 21, 9, 0, 0, 0, loc) // Monday
}

func parse(text string) Result {
	return Parse(text, now(), calendar.DefaultServices())
}

func TestBookIntentAndSlots(t *testing.T) {
	r := parse("I want to book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com")
	if r.Intent != IntentBook {
		t.Fatalf("intent %s", r.Intent)
	}
	if r.Slots.ServiceID != "haircut" || r.Slots.Hour != 14 || r.Slots.AmbiguousTime {
		t.Fatalf("slots %+v", r.Slots)
	}
	if r.Slots.Date.Day() != 22 || r.Slots.Timezone != "America/New_York" {
		t.Fatalf("date or zone %+v", r.Slots)
	}
	if r.Slots.ContactName != "Sam Lee" || r.Slots.ContactChannel != "sam@example.com" {
		t.Fatalf("contact %+v", r.Slots)
	}
}

func TestAmbiguousTimeFlagged(t *testing.T) {
	r := parse("book a consultation tomorrow at 2")
	if !r.Slots.HasTime || !r.Slots.AmbiguousTime || r.Slots.Hour != 2 {
		t.Fatalf("ambiguous slots %+v", r.Slots)
	}
	r = parse("book a consultation tomorrow at 2:30")
	if !r.Slots.AmbiguousTime || r.Slots.Minute != 30 {
		t.Fatalf("ambiguous minutes %+v", r.Slots)
	}
	r = parse("book a consultation tomorrow at 14:30")
	if r.Slots.AmbiguousTime || r.Slots.Hour != 14 || r.Slots.Minute != 30 {
		t.Fatalf("24 hour clock %+v", r.Slots)
	}
}

func TestWeekdayRules(t *testing.T) {
	if d := parse("book a haircut on Wednesday").Slots.Date; d.Day() != 23 {
		t.Fatalf("wednesday %v", d)
	}
	if d := parse("book a haircut on Monday").Slots.Date; d.Day() != 28 {
		t.Fatalf("same weekday should roll a week, got %v", d)
	}
	if d := parse("book a haircut next Wednesday").Slots.Date; d.Day() != 30 {
		t.Fatalf("next wednesday %v", d)
	}
	if d := parse("book a haircut next Sunday").Slots.Date; d.Day() != 27 {
		t.Fatalf("next sunday %v", d)
	}
}

func TestExplicitDates(t *testing.T) {
	if d := parse("book a haircut on 2026-12-29").Slots.Date; d.Day() != 29 {
		t.Fatalf("iso date %v", d)
	}
	if d := parse("book a haircut on December 29").Slots.Date; d.Day() != 29 || d.Month() != time.December {
		t.Fatalf("month day %v", d)
	}
}

func TestIntents(t *testing.T) {
	cases := map[string]Intent{
		"yes":                       IntentConfirm,
		"no":                        IntentDeny,
		"cancel booking BK-0001":    IntentCancel,
		"reschedule my appointment": IntentReschedule,
		"actually 3 PM instead":     IntentCorrect,
		"hello there":               IntentUnknown,
		"dental cleaning":           IntentBook,
		"PM":                        IntentCorrect,
	}
	for text, want := range cases {
		if got := parse(text).Intent; got != want {
			t.Errorf("%q intent %s, want %s", text, got, want)
		}
	}
}

func TestBookingIDAndPhone(t *testing.T) {
	r := parse("cancel BK-0042 please")
	if r.Slots.BookingID != "BK-0042" {
		t.Fatalf("booking id %+v", r.Slots)
	}
	r = parse("my name is Tom Reed, phone 201-555-0142")
	if r.Slots.ContactChannel != "201-555-0142" || r.Slots.ContactName != "Tom Reed" {
		t.Fatalf("phone contact %+v", r.Slots)
	}
	if r.Slots.HasTime {
		t.Fatalf("phone digits read as time %+v", r.Slots)
	}
}

func TestServiceLongestAliasWins(t *testing.T) {
	if got := parse("book physical therapy tomorrow").Slots.ServiceID; got != "physical-therapy" {
		t.Fatalf("service %s", got)
	}
	if got := parse("book a dental cleaning tomorrow").Slots.ServiceID; got != "dental-cleaning" {
		t.Fatalf("service %s", got)
	}
}

func TestTimezoneAliases(t *testing.T) {
	cases := map[string]string{
		"at 2 PM Eastern":  "America/New_York",
		"at 2 PM PT":       "America/Los_Angeles",
		"at 2 PM Central":  "America/Chicago",
		"at 2 PM Mountain": "America/Denver",
		"at 2 PM UTC":      "UTC",
		"at 2 PM":          "",
	}
	for text, want := range cases {
		if got := parse("book a haircut tomorrow " + text).Slots.Timezone; got != want {
			t.Errorf("%q zone %q, want %q", text, got, want)
		}
	}
}

func TestMeridiemAnswer(t *testing.T) {
	if pm, ok := MeridiemAnswer("PM"); !ok || !pm {
		t.Fatal("PM answer")
	}
	if pm, ok := MeridiemAnswer("in the morning"); !ok || pm {
		t.Fatal("morning answer")
	}
	if _, ok := MeridiemAnswer("yes"); ok {
		t.Fatal("yes is not a meridiem answer")
	}
}
