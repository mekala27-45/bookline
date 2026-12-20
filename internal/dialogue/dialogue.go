// Package dialogue is the booking conversation state machine. It fills
// slots one prompt at a time, asks explicit confirmation for ambiguous
// times and timezones, recovers from corrections, and writes bookings
// through the calendar store with idempotency keys.
package dialogue

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
	"github.com/mekala27-45/bookline/internal/notify"
	"github.com/mekala27-45/bookline/internal/parse"
)

// State is the conversation state.
type State string

const (
	StateStart           State = "start"
	StateCollecting      State = "collecting"
	StateConfirmMeridiem State = "confirm_meridiem"
	StateConfirmTimezone State = "confirm_timezone"
	StateConfirmBooking  State = "confirm_booking"
	StateConfirmCancel   State = "confirm_cancel"
	StateDone            State = "done"
	StateCancelled       State = "cancelled"
	StateAbandoned       State = "abandoned"
)

// Reply is one agent turn plus the state after it.
type Reply struct {
	Text     string
	State    State
	Booking  *calendar.Booking
	Payloads []notify.Payload
}

// Turn is one transcript entry. Text is stored redacted.
type Turn struct {
	Speaker string // caller or agent
	Text    string
	At      time.Time
}

// Config wires a session to its dependencies.
type Config struct {
	Store           *calendar.Store
	Queue           *notify.Queue
	Now             func() time.Time
	DefaultTimezone string // IANA name, confirmed with the caller before booking
	SessionID       string
}

// Session is one caller conversation. A session is not safe for
// concurrent use; one call maps to one session.
type Session struct {
	store  *calendar.Store
	queue  *notify.Queue
	now    func() time.Time
	id     string
	state  State
	intent parse.Intent // book, reschedule, or cancel once known

	serviceID string
	date      time.Time
	hasDate   bool
	hour      int
	minute    int
	hasTime   bool
	ambiguous bool
	timezone  string
	tzKnown   bool
	name      string
	channel   string
	bookingID string // target for reschedule and cancel

	bookedKey string // idempotency key of the completed write
	result    *calendar.Booking
	payloads  []notify.Payload
	turns     []Turn
	seq       int
}

// NewSession starts a session in the start state.
func NewSession(cfg Config) *Session {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	tz := cfg.DefaultTimezone
	if tz == "" {
		tz = "America/New_York"
	}
	id := cfg.SessionID
	if id == "" {
		id = "session"
	}
	return &Session{
		store:    cfg.Store,
		queue:    cfg.Queue,
		now:      now,
		id:       id,
		state:    StateStart,
		timezone: tz,
	}
}

// State returns the current conversation state.
func (s *Session) State() State { return s.state }

// Slots exposes filled slot values for evaluation and debugging.
func (s *Session) Slots() map[string]string {
	out := map[string]string{
		"service":  s.serviceID,
		"timezone": s.timezone,
		"name":     s.name,
		"channel":  s.channel,
	}
	if s.hasDate {
		out["date"] = s.date.Format("2006-01-02")
	}
	if s.hasTime {
		out["time"] = fmt.Sprintf("%02d:%02d", s.hour, s.minute)
	}
	if s.bookingID != "" {
		out["booking_id"] = s.bookingID
	}
	return out
}

// Result returns the booking written by this session, if any.
func (s *Session) Result() *calendar.Booking { return s.result }

// Payloads returns notification payloads created by this session. They
// stay pending approval until a named approver acts on the queue.
func (s *Session) Payloads() []notify.Payload { return s.payloads }

var (
	redactEmail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	redactPhone = regexp.MustCompile(`(?:\+?1[\s.-]?)?(?:\(\d{3}\)|\d{3})[\s.-]\d{3}[\s.-]\d{4}`)
)

// Redact masks email addresses and phone numbers for transcript logs.
func Redact(text string) string {
	text = redactEmail.ReplaceAllString(text, "[email]")
	text = redactPhone.ReplaceAllString(text, "[phone]")
	return text
}

// Transcript returns the redacted conversation log.
func (s *Session) Transcript() []Turn {
	out := make([]Turn, len(s.turns))
	copy(out, s.turns)
	return out
}

func (s *Session) log(speaker, text string) {
	s.turns = append(s.turns, Turn{Speaker: speaker, Text: Redact(text), At: s.now()})
}

func (s *Session) reply(text string) Reply {
	s.log("agent", text)
	r := Reply{Text: text, State: s.state, Payloads: s.payloads}
	if s.result != nil {
		b := *s.result
		r.Booking = &b
	}
	return r
}

// Greeting opens the conversation.
func (s *Session) Greeting() Reply {
	names := []string{}
	for _, svc := range s.store.Services() {
		names = append(names, strings.ToLower(svc.Name))
	}
	return s.reply(fmt.Sprintf("Hello, thanks for calling. I can book, reschedule, or cancel an appointment. Services are %s. What would you like to do?",
		strings.Join(names, ", ")))
}

// Turn advances the conversation by one caller utterance.
func (s *Session) Turn(text string) Reply {
	s.log("caller", text)
	if s.state == StateDone || s.state == StateCancelled {
		// A repeated confirmation after completion replays the same
		// booking instead of writing a second one.
		res := parse.Parse(text, s.now(), s.store.Services())
		if res.Intent == parse.IntentConfirm && s.result != nil {
			return s.reply(fmt.Sprintf("That is already set. Booking reference %s for %s on %s.",
				s.result.ID, strings.ToLower(s.result.ServiceName), whenText(s.result.Start)))
		}
		return s.reply("This call is complete. Start a new session for another change.")
	}

	// Meridiem answers resolve a pending ambiguous time first.
	if s.state == StateConfirmMeridiem {
		if pm, ok := parse.MeridiemAnswer(text); ok {
			if pm && s.hour < 12 {
				s.hour += 12
			}
			if !pm && s.hour == 12 {
				s.hour = 0
			}
			s.ambiguous = false
			s.state = StateCollecting
			return s.nextPrompt("")
		}
	}

	res := parse.Parse(text, s.now(), s.store.Services())

	// Timezone confirmation accepts yes, or a different zone name.
	if s.state == StateConfirmTimezone {
		if res.Slots.Timezone != "" {
			s.timezone = res.Slots.Timezone
			s.tzKnown = true
			s.state = StateCollecting
			return s.nextPrompt("")
		}
		if res.Intent == parse.IntentConfirm {
			s.tzKnown = true
			s.state = StateCollecting
			return s.nextPrompt("")
		}
		if res.Intent == parse.IntentDeny {
			return s.reply("Which timezone should I use? For example Eastern, Central, Mountain, or Pacific.")
		}
	}

	// Final confirmation gates the write.
	if s.state == StateConfirmBooking && res.Intent == parse.IntentConfirm {
		return s.commit()
	}
	if s.state == StateConfirmCancel && res.Intent == parse.IntentConfirm {
		return s.commitCancel()
	}
	if (s.state == StateConfirmBooking || s.state == StateConfirmCancel) && res.Intent == parse.IntentDeny {
		s.state = StateCollecting
		return s.reply("No problem, nothing is booked yet. What should change: service, date, time, or contact details?")
	}

	s.applyIntent(res)
	s.applySlots(res)

	if res.Intent == parse.IntentUnknown && s.intent == "" {
		return s.reply("I can help book, reschedule, or cancel an appointment. Which would you like?")
	}
	return s.nextPrompt("")
}

func (s *Session) applyIntent(res parse.Result) {
	switch res.Intent {
	case parse.IntentBook, parse.IntentReschedule, parse.IntentCancel:
		// A correction keeps the working intent. A fresh verb switches
		// it. A bare slot answer with no verb never switches it, so a
		// date answer during a reschedule stays a reschedule.
		if s.intent == "" || (res.ExplicitIntent && !res.Correction) {
			s.intent = res.Intent
		}
	case parse.IntentCorrect:
		if s.intent == "" {
			s.intent = parse.IntentBook
		}
	}
}

func (s *Session) applySlots(res parse.Result) {
	sl := res.Slots
	if sl.ServiceID != "" {
		s.serviceID = sl.ServiceID
	}
	if sl.HasDate {
		s.date, s.hasDate = sl.Date, true
	}
	if sl.HasTime {
		s.hour, s.minute, s.hasTime, s.ambiguous = sl.Hour, sl.Minute, true, sl.AmbiguousTime
	}
	if sl.Timezone != "" {
		s.timezone, s.tzKnown = sl.Timezone, true
	}
	if sl.ContactName != "" {
		s.name = sl.ContactName
	}
	if sl.ContactChannel != "" {
		s.channel = sl.ContactChannel
	}
	if sl.BookingID != "" {
		s.bookingID = sl.BookingID
	}
}

// startTime builds the candidate start in the confirmed timezone.
func (s *Session) startTime() (time.Time, error) {
	loc, err := time.LoadLocation(s.timezone)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(s.date.Year(), s.date.Month(), s.date.Day(), s.hour, s.minute, 0, 0, loc), nil
}

func whenText(t time.Time) string {
	return fmt.Sprintf("%s at %s %s", t.Format("Monday, January 2"), t.Format("3:04 PM"), t.Format("MST"))
}

func (s *Session) serviceName() string {
	if svc, ok := s.store.Service(s.serviceID); ok {
		return strings.ToLower(svc.Name)
	}
	return s.serviceID
}

// nextPrompt asks for the next missing piece, or moves to confirmation.
// prefix carries a recovery note such as a conflict explanation.
func (s *Session) nextPrompt(prefix string) Reply {
	s.state = StateCollecting
	join := func(msg string) string {
		if prefix == "" {
			return msg
		}
		return prefix + " " + msg
	}

	if s.intent == parse.IntentCancel || s.intent == parse.IntentReschedule {
		if s.bookingID == "" && s.channel == "" {
			return s.reply(join("What is the booking reference, or the email or phone number on the booking?"))
		}
		target, errText := s.findTarget()
		if errText != "" {
			s.bookingID, s.channel = "", ""
			return s.reply(join(errText))
		}
		s.bookingID = target.ID
		if s.intent == parse.IntentCancel {
			s.state = StateConfirmCancel
			return s.reply(join(fmt.Sprintf("I found booking %s, %s on %s for %s. Should I cancel it?",
				target.ID, strings.ToLower(target.ServiceName), whenText(target.Start), target.ContactName)))
		}
		// Reschedule keeps the original service and contact.
		s.serviceID = target.ServiceID
		s.name = target.ContactName
		s.channel = target.ContactChannel
		if !s.hasDate {
			return s.reply(join(fmt.Sprintf("Booking %s is %s on %s. What new date works?",
				target.ID, strings.ToLower(target.ServiceName), whenText(target.Start))))
		}
		if !s.hasTime {
			return s.reply(join("What new time works?"))
		}
		if s.ambiguous {
			s.state = StateConfirmMeridiem
			return s.reply(join(fmt.Sprintf("Is that %d AM or %d PM?", s.hour, s.hour)))
		}
		if !s.tzKnown {
			s.state = StateConfirmTimezone
			return s.reply(join(fmt.Sprintf("I have the new time in %s. Is that the right timezone?", zoneLabel(s.timezone))))
		}
		if msg := s.slotProblem(); msg != "" {
			return s.reply(join(msg))
		}
		start, _ := s.startTime()
		s.state = StateConfirmBooking
		return s.reply(join(fmt.Sprintf("Move booking %s, %s, to %s? Say yes to confirm.",
			target.ID, strings.ToLower(target.ServiceName), whenText(start))))
	}

	// Booking flow.
	if s.serviceID == "" {
		names := []string{}
		for _, svc := range s.store.Services() {
			names = append(names, strings.ToLower(svc.Name))
		}
		return s.reply(join(fmt.Sprintf("Which service? Options are %s.", strings.Join(names, ", "))))
	}
	if !s.hasDate {
		return s.reply(join(fmt.Sprintf("What date for the %s?", s.serviceName())))
	}
	if !s.hasTime {
		return s.reply(join(fmt.Sprintf("What time on %s?", s.date.Format("Monday, January 2"))))
	}
	if s.ambiguous {
		s.state = StateConfirmMeridiem
		return s.reply(join(fmt.Sprintf("Is that %d AM or %d PM?", s.hour, s.hour)))
	}
	if s.name == "" {
		return s.reply(join("What name should the booking be under?"))
	}
	if s.channel == "" {
		return s.reply(join("What email or phone number should the confirmation go to?"))
	}
	if !s.tzKnown {
		s.state = StateConfirmTimezone
		return s.reply(join(fmt.Sprintf("I have that time in %s. Is that the right timezone?", zoneLabel(s.timezone))))
	}
	if msg := s.slotProblem(); msg != "" {
		return s.reply(join(msg))
	}
	start, _ := s.startTime()
	s.state = StateConfirmBooking
	return s.reply(join(fmt.Sprintf("Please confirm: %s on %s for %s, confirmation to %s. Say yes to book.",
		s.serviceName(), whenText(start), s.name, s.channel)))
}

// slotProblem validates the candidate slot and returns a recovery
// prompt with alternatives when the slot cannot be booked. The bad
// time is cleared so the caller picks again; other slots stay filled.
func (s *Session) slotProblem() string {
	start, err := s.startTime()
	if err != nil {
		s.tzKnown = false
		return "That timezone is not one I recognize. Which timezone should I use?"
	}
	err = s.store.Check(s.serviceID, start)
	if err == nil {
		return ""
	}
	alts := s.store.NearestAlternatives(s.serviceID, start, 3)
	altText := ""
	if len(alts) > 0 {
		parts := []string{}
		for _, a := range alts {
			parts = append(parts, a.Format("3:04 PM"))
		}
		altText = fmt.Sprintf(" Open times that day include %s. Which works?", strings.Join(parts, ", "))
	}
	s.hasTime = false
	switch err {
	case calendar.ErrPastTime:
		s.hasDate = false
		return fmt.Sprintf("%s is in the past. What date and time work instead?", whenText(start))
	case calendar.ErrOutsideHours:
		if altText == "" {
			s.hasDate = false
			return fmt.Sprintf("We are closed then. Hours are %s. What date and time work?", s.store.HoursText())
		}
		return fmt.Sprintf("%s is outside business hours.%s", whenText(start), altText)
	case calendar.ErrConflict:
		return fmt.Sprintf("%s is already booked for %s.%s", whenText(start), s.serviceName(), altText)
	default:
		return "That slot cannot be booked. What date and time work instead?"
	}
}

func (s *Session) findTarget() (calendar.Booking, string) {
	if s.bookingID != "" {
		if b, ok := s.store.Get(s.bookingID); ok && b.Status == calendar.StatusBooked {
			return b, ""
		}
		return calendar.Booking{}, "I cannot find an active booking with that reference. What is the booking reference, or the email or phone number on the booking?"
	}
	found := s.store.FindByContact(s.channel)
	if len(found) == 0 {
		return calendar.Booking{}, "I cannot find an active booking for that contact. What is the booking reference?"
	}
	if len(found) > 1 && s.serviceID != "" {
		for _, b := range found {
			if b.ServiceID == s.serviceID {
				return b, ""
			}
		}
	}
	return found[0], ""
}

// commit performs the confirmed write. The idempotency key is stable
// for the session plus slot fingerprint, so a retried confirmation
// replays instead of double booking.
func (s *Session) commit() Reply {
	start, err := s.startTime()
	if err != nil {
		s.state = StateCollecting
		return s.nextPrompt("That timezone is not one I recognize.")
	}
	if s.intent == parse.IntentReschedule {
		b, err := s.store.Reschedule(s.bookingID, start)
		if err != nil {
			s.hasTime = false
			s.state = StateCollecting
			return s.nextPrompt(s.problemText(err, start))
		}
		s.result = &b
		s.state = StateDone
		if s.queue != nil {
			s.payloads = s.queue.EnqueueForBooking(b)
		}
		return s.reply(fmt.Sprintf("Done. Booking %s, %s, is moved to %s. A confirmation message is ready for approval before sending.",
			b.ID, strings.ToLower(b.ServiceName), whenText(b.Start)))
	}

	s.seq++
	key := fmt.Sprintf("%s|%s|%s|%s", s.id, s.serviceID, start.UTC().Format(time.RFC3339), strings.ToLower(s.channel))
	b, replayed, err := s.store.Book(calendar.Request{
		ServiceID:      s.serviceID,
		Start:          start,
		ContactName:    s.name,
		ContactChannel: s.channel,
		IdempotencyKey: key,
	})
	if err != nil {
		s.hasTime = false
		s.state = StateCollecting
		return s.nextPrompt(s.problemText(err, start))
	}
	s.bookedKey = key
	s.result = &b
	s.state = StateDone
	if s.queue != nil && !replayed {
		s.payloads = s.queue.EnqueueForBooking(b)
	}
	return s.reply(fmt.Sprintf("Booked. %s on %s for %s. Booking reference %s. A confirmation and reminder are ready for approval before sending.",
		b.ServiceName, whenText(b.Start), b.ContactName, b.ID))
}

func (s *Session) commitCancel() Reply {
	b, err := s.store.Cancel(s.bookingID)
	if err != nil {
		s.state = StateCollecting
		return s.reply("I cannot cancel that booking. What is the booking reference?")
	}
	s.result = &b
	s.state = StateCancelled
	if s.queue != nil {
		s.payloads = []notify.Payload{s.queue.EnqueueCancellation(b)}
	}
	return s.reply(fmt.Sprintf("Cancelled. Booking %s, %s on %s, is cancelled. A cancellation message is ready for approval before sending.",
		b.ID, strings.ToLower(b.ServiceName), whenText(b.Start)))
}

func (s *Session) problemText(err error, start time.Time) string {
	alts := s.store.NearestAlternatives(s.serviceID, start, 3)
	altText := ""
	if len(alts) > 0 {
		parts := []string{}
		for _, a := range alts {
			parts = append(parts, a.Format("3:04 PM"))
		}
		altText = fmt.Sprintf(" Open times that day include %s.", strings.Join(parts, ", "))
	}
	switch err {
	case calendar.ErrConflict:
		return fmt.Sprintf("That time was just taken.%s What time works?", altText)
	case calendar.ErrOutsideHours:
		return fmt.Sprintf("That time is outside business hours.%s What time works?", altText)
	case calendar.ErrPastTime:
		s.hasDate = false
		return "That time is in the past. What date and time work?"
	default:
		return "That slot cannot be booked. What date and time work?"
	}
}

func zoneLabel(zone string) string {
	switch zone {
	case "America/New_York":
		return "Eastern time"
	case "America/Chicago":
		return "Central time"
	case "America/Denver":
		return "Mountain time"
	case "America/Los_Angeles":
		return "Pacific time"
	default:
		return zone
	}
}
