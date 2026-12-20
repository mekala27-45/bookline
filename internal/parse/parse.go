// Package parse turns one caller utterance into an intent plus slot
// values. Parsing is deterministic and offline. Ambiguous values are
// flagged, never guessed.
package parse

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
)

// Intent is what the caller wants to do.
type Intent string

const (
	IntentUnknown    Intent = "unknown"
	IntentBook       Intent = "book"
	IntentReschedule Intent = "reschedule"
	IntentCancel     Intent = "cancel"
	IntentConfirm    Intent = "confirm"
	IntentDeny       Intent = "deny"
	IntentCorrect    Intent = "correct"
)

// Slots holds values extracted from one utterance. Empty fields mean the
// utterance did not carry that value.
type Slots struct {
	ServiceID      string
	Date           time.Time // calendar day, midnight in the reference zone
	HasDate        bool
	Hour           int
	Minute         int
	HasTime        bool
	AmbiguousTime  bool // hour given with no AM or PM marker
	Timezone       string
	ContactName    string
	ContactChannel string
	BookingID      string
}

// Result is the parse outcome for one utterance.
type Result struct {
	Intent     Intent
	Slots      Slots
	Correction bool
	// ExplicitIntent is true when the utterance carried an intent verb.
	// Bare slot answers such as a date or time leave it false so the
	// dialogue can keep the working intent.
	ExplicitIntent bool
	Raw            string
}

var (
	emailRe    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phoneRe    = regexp.MustCompile(`(?:\+?1[\s.-]?)?(?:\(\d{3}\)|\d{3})[\s.-]\d{3}[\s.-]\d{4}`)
	bookingRe  = regexp.MustCompile(`(?i)\bBK-\d{4}\b`)
	isoDateRe  = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	monthDayRe = regexp.MustCompile(`(?i)\b(january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sep|sept|oct|nov|dec)\s+(\d{1,2})(?:st|nd|rd|th)?\b`)
	timeRe     = regexp.MustCompile(`(?i)\b(\d{1,2})(?::(\d{2}))?\s*(am|pm|a\.m\.|p\.m\.)?\b`)
	clock24Re  = regexp.MustCompile(`\b([01]\d|2[0-3]):([0-5]\d)\b`)
	nameRe     = regexp.MustCompile(`(?i)(?:my name is|name is|i am|this is)\s+([A-Za-z][A-Za-z'-]+(?:\s+[A-Za-z][A-Za-z'-]+){0,2})`)
)

var monthNames = map[string]time.Month{
	"january": time.January, "jan": time.January,
	"february": time.February, "feb": time.February,
	"march": time.March, "mar": time.March,
	"april": time.April, "apr": time.April,
	"may":  time.May,
	"june": time.June, "jun": time.June,
	"july": time.July, "jul": time.July,
	"august": time.August, "aug": time.August,
	"september": time.September, "sep": time.September, "sept": time.September,
	"october": time.October, "oct": time.October,
	"november": time.November, "nov": time.November,
	"december": time.December, "dec": time.December,
}

var weekdayNames = map[string]time.Weekday{
	"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday,
	"wednesday": time.Wednesday, "thursday": time.Thursday,
	"friday": time.Friday, "saturday": time.Saturday,
}

// timezoneAliases maps spoken zone names to IANA zone names. A bare
// offset word still counts as an explicit timezone choice.
var timezoneAliases = []struct {
	phrase string
	zone   string
}{
	{"america/new_york", "America/New_York"},
	{"eastern", "America/New_York"},
	{"america/chicago", "America/Chicago"},
	{"central", "America/Chicago"},
	{"america/denver", "America/Denver"},
	{"mountain", "America/Denver"},
	{"america/los_angeles", "America/Los_Angeles"},
	{"pacific", "America/Los_Angeles"},
	{"utc", "UTC"},
	{"gmt", "UTC"},
}

var stopNames = map[string]bool{
	"calling": true, "looking": true, "here": true, "trying": true,
	"book": true, "booking": true, "cancel": true, "reschedule": true,
}

// Parse extracts intent and slots from one utterance. now anchors
// relative dates such as tomorrow and weekday names. services is the
// catalog used for service matching, longest alias first.
func Parse(text string, now time.Time, services []calendar.Service) Result {
	raw := strings.TrimSpace(text)
	lower := strings.ToLower(raw)
	res := Result{Intent: IntentUnknown, Raw: raw}

	res.Slots.ServiceID = matchService(lower, services)
	res.Slots.BookingID = strings.ToUpper(bookingRe.FindString(raw))
	if m := emailRe.FindString(raw); m != "" {
		res.Slots.ContactChannel = strings.ToLower(m)
	} else if m := phoneRe.FindString(raw); m != "" {
		res.Slots.ContactChannel = m
	}
	res.Slots.ContactName = matchName(raw)
	res.Slots.Timezone = matchTimezone(lower)
	parseDate(lower, now, &res.Slots)
	parseTime(lower, &res.Slots)

	res.Correction = containsAny(lower, "actually", "instead", "change it to", "make it", "correction", "no wait", "rather")
	res.Intent, res.ExplicitIntent = detectIntent(lower, res)
	return res
}

func detectIntent(lower string, res Result) (Intent, bool) {
	trimmed := strings.Trim(lower, " .!?,")
	switch trimmed {
	case "yes", "yeah", "yep", "confirm", "confirmed", "that works", "sounds good", "correct", "ok", "okay", "sure", "please do":
		return IntentConfirm, true
	case "no", "nope", "not that", "never mind", "nevermind", "stop":
		return IntentDeny, true
	case "am", "a.m.", "morning":
		return IntentCorrect, true
	case "pm", "p.m.", "afternoon", "evening":
		return IntentCorrect, true
	}
	switch {
	case containsAny(lower, "cancel", "call off"):
		return IntentCancel, true
	case containsAny(lower, "reschedule", "move my", "move the", "push my", "shift my"):
		return IntentReschedule, true
	case res.Correction && (res.Slots.HasTime || res.Slots.HasDate || res.Slots.ServiceID != ""):
		return IntentCorrect, true
	case containsAny(lower, "book", "schedule", "appointment", "reserve", "set up", "need a", "need an", "want a", "want an"):
		return IntentBook, true
	case res.Slots.ServiceID != "" || res.Slots.HasDate || res.Slots.HasTime:
		// Bare slot answers during slot filling carry no verb.
		return IntentBook, false
	}
	return IntentUnknown, false
}

func matchService(lower string, services []calendar.Service) string {
	bestID, bestLen := "", 0
	for _, svc := range services {
		for _, alias := range svc.Aliases {
			if strings.Contains(lower, alias) && len(alias) > bestLen {
				bestID, bestLen = svc.ID, len(alias)
			}
		}
	}
	return bestID
}

func matchName(raw string) string {
	m := nameRe.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	words := strings.Fields(m[1])
	kept := words[:0]
	for _, w := range words {
		if stopNames[strings.ToLower(w)] {
			break
		}
		kept = append(kept, w)
	}
	if len(kept) == 0 {
		return ""
	}
	// Title case each word for display.
	for i, w := range kept {
		kept[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
	}
	return strings.Join(kept, " ")
}

func matchTimezone(lower string) string {
	for _, a := range timezoneAliases {
		if strings.Contains(lower, a.phrase) {
			return a.zone
		}
	}
	// Short zone codes need word boundaries so they do not match
	// inside other words.
	for code, zone := range map[string]string{
		"et": "America/New_York", "est": "America/New_York", "edt": "America/New_York",
		"ct": "America/Chicago", "cst": "America/Chicago", "cdt": "America/Chicago",
		"mt": "America/Denver", "mst": "America/Denver", "mdt": "America/Denver",
		"pt": "America/Los_Angeles", "pst": "America/Los_Angeles", "pdt": "America/Los_Angeles",
	} {
		if regexp.MustCompile(`\b` + code + `\b`).MatchString(lower) {
			return zone
		}
	}
	return ""
}

func parseDate(lower string, now time.Time, s *Slots) {
	loc := now.Location()
	day := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	}
	if m := isoDateRe.FindStringSubmatch(lower); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		s.Date = time.Date(y, time.Month(mo), d, 0, 0, 0, 0, loc)
		s.HasDate = true
		return
	}
	if m := monthDayRe.FindStringSubmatch(lower); m != nil {
		d, _ := strconv.Atoi(m[2])
		year := now.Year()
		candidate := time.Date(year, monthNames[m[1]], d, 0, 0, 0, 0, loc)
		if candidate.Before(day(now)) {
			candidate = candidate.AddDate(1, 0, 0)
		}
		s.Date = candidate
		s.HasDate = true
		return
	}
	switch {
	case strings.Contains(lower, "day after tomorrow"):
		s.Date = day(now).AddDate(0, 0, 2)
		s.HasDate = true
		return
	case strings.Contains(lower, "tomorrow"):
		s.Date = day(now).AddDate(0, 0, 1)
		s.HasDate = true
		return
	case strings.Contains(lower, "today"):
		s.Date = day(now)
		s.HasDate = true
		return
	}
	for name, wd := range weekdayNames {
		idx := strings.Index(lower, name)
		if idx < 0 {
			continue
		}
		// Bare weekday means the next occurrence strictly after today.
		// "next Tuesday" means the occurrence in the following week when
		// that weekday is still ahead this week, matching common usage
		// in booking calls. Both rules are documented for callers.
		delta := (int(wd) - int(now.Weekday()) + 7) % 7
		if delta == 0 {
			delta = 7
		}
		if strings.Contains(lower[:idx], "next ") && delta < 7 {
			// Only push a week when the plain reading lands this week
			// and the caller said next. A same weekday request already
			// landed a week out above.
			if int(wd) > int(now.Weekday()) {
				delta += 7
			}
		}
		s.Date = day(now).AddDate(0, 0, delta)
		s.HasDate = true
		return
	}
}

func parseTime(lower string, s *Slots) {
	// Strip dates and booking IDs so their digits are not read as times.
	cleaned := isoDateRe.ReplaceAllString(lower, " ")
	cleaned = bookingRe.ReplaceAllString(cleaned, " ")
	cleaned = phoneRe.ReplaceAllString(cleaned, " ")

	if m := clock24Re.FindStringSubmatch(cleaned); m != nil {
		// A 24 hour clock value with a leading zero or an hour above 12
		// is unambiguous. Values like 2:30 fall through to the 12 hour
		// rule below and stay ambiguous without a marker.
		h, _ := strconv.Atoi(m[1])
		if h > 12 || strings.HasPrefix(m[1], "0") {
			s.Hour = h
			s.Minute, _ = strconv.Atoi(m[2])
			s.HasTime = true
			return
		}
	}
	for _, m := range timeRe.FindAllStringSubmatch(cleaned, -1) {
		h, err := strconv.Atoi(m[1])
		if err != nil || h < 1 || h > 12 {
			continue
		}
		minute := 0
		if m[2] != "" {
			minute, _ = strconv.Atoi(m[2])
		}
		marker := strings.ReplaceAll(m[3], ".", "")
		// A bare number with no minutes and no marker only counts as a
		// time when it follows a time cue word. This keeps counts and
		// dates from becoming times.
		if m[2] == "" && marker == "" && !hasTimeCue(cleaned, m[0]) {
			continue
		}
		s.Minute = minute
		s.HasTime = true
		switch marker {
		case "am":
			if h == 12 {
				h = 0
			}
			s.Hour = h
		case "pm":
			if h != 12 {
				h += 12
			}
			s.Hour = h
		default:
			s.Hour = h
			s.AmbiguousTime = true
		}
		return
	}
}

func hasTimeCue(text, token string) bool {
	idx := strings.Index(text, token)
	if idx < 0 {
		return false
	}
	before := text[:idx]
	for _, cue := range []string{"at ", "around ", "by ", "o'clock", "oclock"} {
		if strings.HasSuffix(strings.TrimSpace(before), strings.TrimSpace(cue)) || strings.Contains(text, "o'clock") || strings.Contains(text, "oclock") {
			return true
		}
	}
	return strings.Contains(text, "o'clock") || strings.Contains(text, "oclock")
}

// MeridiemAnswer reports whether a short utterance answers an AM or PM
// question, and which side it picks.
func MeridiemAnswer(text string) (pm bool, ok bool) {
	switch strings.Trim(strings.ToLower(strings.TrimSpace(text)), " .!?") {
	case "pm", "p.m.", "afternoon", "evening", "in the afternoon", "in the evening":
		return true, true
	case "am", "a.m.", "morning", "in the morning":
		return false, true
	}
	return false, false
}

func containsAny(text string, phrases ...string) bool {
	for _, p := range phrases {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}
