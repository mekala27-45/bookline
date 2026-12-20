// Package eval runs scripted dialogues against fresh calendar stores
// and scores task completion, slot accuracy, correction recovery,
// conflict handling, ambiguity confirmation, and idempotency.
package eval

import (
	"fmt"
	"strings"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
	"github.com/mekala27-45/bookline/internal/dialogue"
	"github.com/mekala27-45/bookline/internal/notify"
)

// Case is one scripted dialogue with expected final slots.
type Case struct {
	Name            string
	Seed            []calendar.Request // pre booked slots, for conflicts and changes
	Turns           []string
	ExpectState     dialogue.State
	ExpectSlots     map[string]string
	ExpectActive    int  // active bookings in the store at the end
	Correction      bool // dialogue contains a correction to recover from
	Conflict        bool // dialogue hits a taken or closed slot
	Ambiguity       bool // dialogue must ask an explicit confirmation question
	CheckIdempotent bool // final yes is repeated and must not double book
}

// CaseResult is the scored outcome of one case.
type CaseResult struct {
	Name          string
	Completed     bool
	SlotsMatched  int
	SlotsExpected int
	Detail        string
}

// Report aggregates metrics across cases. Rates are fractions from 0
// to 1 computed from the case outcomes, never hard coded.
type Report struct {
	Cases              int
	TaskCompletion     float64
	SlotAccuracy       float64
	CorrectionRecovery float64
	CorrectionCases    int
	ConflictHandling   float64
	ConflictCases      int
	AmbiguityConfirm   float64
	AmbiguityCases     int
	Idempotency        float64
	IdempotencyCases   int
	Results            []CaseResult
}

// BaseNow is the fixed clock for evaluation: Monday, December 21, 2026,
// 9:00 AM Eastern.
func BaseNow() time.Time {
	loc, _ := time.LoadLocation("America/New_York")
	return time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
}

func at(day, hour, minute int) time.Time {
	loc, _ := time.LoadLocation("America/New_York")
	return time.Date(2026, 12, day, hour, minute, 0, 0, loc)
}

func seed(service string, start time.Time, channel string) calendar.Request {
	return calendar.Request{
		ServiceID:      service,
		Start:          start,
		ContactName:    "Seed Caller",
		ContactChannel: channel,
		IdempotencyKey: "seed|" + service + "|" + start.Format(time.RFC3339) + "|" + channel,
	}
}

// Cases returns the labeled scripted dialogues.
func Cases() []Case {
	return []Case{
		{
			Name: "one shot booking with timezone",
			Turns: []string{
				"I want to book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "date": "2026-12-22", "time": "14:00", "timezone": "America/New_York", "name": "Sam Lee"},
			ExpectActive: 1,
		},
		{
			Name: "slot by slot booking",
			Turns: []string{
				"I need an appointment",
				"dental cleaning",
				"Wednesday",
				"10 AM",
				"my name is Priya Nair",
				"priya@example.com",
				"yes", // timezone confirmation
				"yes", // booking confirmation
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "dental-cleaning", "date": "2026-12-23", "time": "10:00", "name": "Priya Nair"},
			ExpectActive: 1,
			Ambiguity:    true,
		},
		{
			Name: "ambiguous hour confirmed as PM",
			Turns: []string{
				"Book a consultation tomorrow at 2. My name is Alex Kim, email alex@example.com, Eastern",
				"PM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "consultation", "date": "2026-12-22", "time": "14:00"},
			ExpectActive: 1,
			Ambiguity:    true,
		},
		{
			Name: "ambiguous hour confirmed as AM then corrected",
			Turns: []string{
				"Book a haircut tomorrow at 11. My name is Jo Park, email jo@example.com, Eastern",
				"AM",
				"actually make it 1 PM instead",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "time": "13:00"},
			ExpectActive: 1,
			Correction:   true,
			Ambiguity:    true,
		},
		{
			Name: "time correction before confirmation",
			Turns: []string{
				"Book physical therapy on Friday at 9 AM Eastern. My name is Maria Diaz, email maria@example.com",
				"actually 11 AM instead",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "physical-therapy", "date": "2026-12-25", "time": "11:00"},
			ExpectActive: 1,
			Correction:   true,
		},
		{
			Name: "date correction before confirmation",
			Turns: []string{
				"Book an oil change tomorrow at 10 AM Eastern. My name is Tom Reed, email tom@example.com",
				"no wait, Thursday instead",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "oil-change", "date": "2026-12-24", "time": "10:00"},
			ExpectActive: 1,
			Correction:   true,
		},
		{
			Name: "conflict offers alternatives",
			Seed: []calendar.Request{seed("haircut", at(22, 14, 0), "other@example.com")},
			Turns: []string{
				"Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com",
				"2:30 PM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "time": "14:30"},
			ExpectActive: 2,
			Conflict:     true,
		},
		{
			Name: "outside hours recovery",
			Turns: []string{
				"Book a consultation tomorrow at 7 PM Eastern. My name is Alex Kim, email alex@example.com",
				"4 PM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "consultation", "time": "16:00"},
			ExpectActive: 1,
			Conflict:     true,
		},
		{
			Name: "sunday closed recovery",
			Turns: []string{
				"Book a haircut on Sunday at 11 AM Eastern. My name is Jo Park, email jo@example.com",
				"Monday at 11 AM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "date": "2026-12-28", "time": "11:00"},
			ExpectActive: 1,
			Conflict:     true,
		},
		{
			Name: "past time recovery",
			Turns: []string{
				"Book a haircut today at 8 AM Eastern. My name is Sam Lee, email sam@example.com",
				"tomorrow at 10 AM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "date": "2026-12-22", "time": "10:00"},
			ExpectActive: 1,
			Conflict:     true,
		},
		{
			Name: "reschedule by booking reference",
			Seed: []calendar.Request{seed("consultation", at(22, 10, 0), "alex@example.com")},
			Turns: []string{
				"I need to reschedule booking BK-0001",
				"Thursday at 3 PM Eastern",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "consultation", "date": "2026-12-24", "time": "15:00", "booking_id": "BK-0001"},
			ExpectActive: 1,
		},
		{
			Name: "reschedule into conflict recovers",
			Seed: []calendar.Request{
				seed("haircut", at(22, 10, 0), "sam@example.com"),
				seed("haircut", at(22, 11, 0), "other@example.com"),
			},
			Turns: []string{
				"Reschedule BK-0001 to tomorrow at 11 AM Eastern",
				"11:30 AM",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "time": "11:30"},
			ExpectActive: 2,
			Conflict:     true,
		},
		{
			Name: "cancel by contact email",
			Seed: []calendar.Request{seed("dental-cleaning", at(23, 10, 0), "priya@example.com")},
			Turns: []string{
				"Cancel my appointment, email priya@example.com",
				"yes",
			},
			ExpectState:  dialogue.StateCancelled,
			ExpectSlots:  map[string]string{"booking_id": "BK-0001"},
			ExpectActive: 0,
		},
		{
			Name: "cancel denied keeps booking",
			Seed: []calendar.Request{seed("haircut", at(22, 10, 0), "sam@example.com")},
			Turns: []string{
				"Cancel booking BK-0001",
				"no",
			},
			ExpectState:  dialogue.StateCollecting,
			ExpectSlots:  map[string]string{"booking_id": "BK-0001"},
			ExpectActive: 1,
		},
		{
			Name: "repeated confirmation is idempotent",
			Turns: []string{
				"Book a haircut tomorrow at 3 PM Eastern. My name is Sam Lee, email sam@example.com",
				"yes",
				"yes",
			},
			ExpectState:     dialogue.StateDone,
			ExpectSlots:     map[string]string{"service": "haircut", "time": "15:00"},
			ExpectActive:    1,
			CheckIdempotent: true,
		},
		{
			Name: "unknown opening recovers",
			Turns: []string{
				"hello there",
				"book a consultation tomorrow at 1 PM Eastern, my name is Alex Kim, email alex@example.com",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "consultation", "time": "13:00"},
			ExpectActive: 1,
		},
		{
			Name: "explicit pacific timezone",
			Turns: []string{
				"Book a consultation tomorrow at 10 AM Pacific. My name is Dana Wu, email dana@example.com",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "consultation", "time": "10:00", "timezone": "America/Los_Angeles"},
			ExpectActive: 1,
		},
		{
			Name: "timezone switch at confirmation",
			Turns: []string{
				"Book a haircut tomorrow at 2 PM. My name is Sam Lee, email sam@example.com",
				"Central",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "haircut", "time": "14:00", "timezone": "America/Chicago"},
			ExpectActive: 1,
			Ambiguity:    true,
		},
		{
			Name: "phone contact booking",
			Turns: []string{
				"Book an oil change on Saturday at 11 AM Eastern. My name is Tom Reed, phone 201-555-0142",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "oil-change", "date": "2026-12-26", "time": "11:00", "channel": "201-555-0142"},
			ExpectActive: 1,
		},
		{
			Name: "explicit calendar date",
			Turns: []string{
				"Book physical therapy on December 29 at 9:30 AM Eastern. My name is Maria Diaz, email maria@example.com",
				"yes",
			},
			ExpectState:  dialogue.StateDone,
			ExpectSlots:  map[string]string{"service": "physical-therapy", "date": "2026-12-29", "time": "09:30"},
			ExpectActive: 1,
		},
	}
}

// Run executes every case against a fresh store and scores the results.
func Run(cases []Case) Report {
	rep := Report{Cases: len(cases)}
	completed, slotsHit, slotsTotal := 0, 0, 0
	corrHit, confHit, ambHit, idemHit := 0, 0, 0, 0

	for _, c := range cases {
		store := calendar.NewStore(calendar.DefaultServices(), calendar.DefaultHours())
		now := BaseNow()
		store.SetClock(func() time.Time { return now })
		for _, req := range c.Seed {
			if _, _, err := store.Book(req); err != nil {
				panic(fmt.Sprintf("seed failed in case %q: %v", c.Name, err))
			}
		}
		queue := notify.NewQueue()
		queue.SetClock(func() time.Time { return now })
		session := dialogue.NewSession(dialogue.Config{
			Store: store, Queue: queue,
			Now:       func() time.Time { return now },
			SessionID: "eval",
		})

		askedAmbiguity := false
		var last dialogue.Reply
		for _, turn := range c.Turns {
			last = session.Turn(turn)
			if last.State == dialogue.StateConfirmMeridiem || last.State == dialogue.StateConfirmTimezone {
				askedAmbiguity = true
			}
		}

		slots := session.Slots()
		hit := 0
		for k, want := range c.ExpectSlots {
			if slots[k] == want {
				hit++
			}
		}
		slotsHit += hit
		slotsTotal += len(c.ExpectSlots)

		done := last.State == c.ExpectState && hit == len(c.ExpectSlots) && store.ActiveCount() == c.ExpectActive
		if done {
			completed++
		}
		if c.Correction {
			rep.CorrectionCases++
			if done {
				corrHit++
			}
		}
		if c.Conflict {
			rep.ConflictCases++
			if done {
				confHit++
			}
		}
		if c.Ambiguity {
			rep.AmbiguityCases++
			if askedAmbiguity && done {
				ambHit++
			}
		}
		if c.CheckIdempotent {
			rep.IdempotencyCases++
			// Seeds plus exactly one session booking, even after the
			// repeated yes.
			if store.Count() == len(c.Seed)+1 && done {
				idemHit++
			}
		}
		detail := fmt.Sprintf("state %s, active %d", last.State, store.ActiveCount())
		if !done {
			detail += fmt.Sprintf(", slots %v, last reply: %s", slots, last.Text)
		}
		rep.Results = append(rep.Results, CaseResult{
			Name: c.Name, Completed: done,
			SlotsMatched: hit, SlotsExpected: len(c.ExpectSlots),
			Detail: detail,
		})
	}

	rate := func(hit, total int) float64 {
		if total == 0 {
			return 1
		}
		return float64(hit) / float64(total)
	}
	rep.TaskCompletion = rate(completed, len(cases))
	rep.SlotAccuracy = rate(slotsHit, slotsTotal)
	rep.CorrectionRecovery = rate(corrHit, rep.CorrectionCases)
	rep.ConflictHandling = rate(confHit, rep.ConflictCases)
	rep.AmbiguityConfirm = rate(ambHit, rep.AmbiguityCases)
	rep.Idempotency = rate(idemHit, rep.IdempotencyCases)
	return rep
}

// String renders the report as plain text lines.
func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "cases %d\n", r.Cases)
	fmt.Fprintf(&b, "task completion %.3f\n", r.TaskCompletion)
	fmt.Fprintf(&b, "slot accuracy %.3f\n", r.SlotAccuracy)
	fmt.Fprintf(&b, "correction recovery %.3f over %d cases\n", r.CorrectionRecovery, r.CorrectionCases)
	fmt.Fprintf(&b, "conflict handling %.3f over %d cases\n", r.ConflictHandling, r.ConflictCases)
	fmt.Fprintf(&b, "ambiguity confirmation %.3f over %d cases\n", r.AmbiguityConfirm, r.AmbiguityCases)
	fmt.Fprintf(&b, "idempotency %.3f over %d cases\n", r.Idempotency, r.IdempotencyCases)
	for _, res := range r.Results {
		status := "pass"
		if !res.Completed {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "%s %s (%s)\n", status, res.Name, res.Detail)
	}
	return b.String()
}
