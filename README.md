# bookline

Appointment booking dialogue service in Go. Text first, with a voice
adapter boundary for speech providers. The core handles booking,
rescheduling, and cancellation as a slot filling state machine with
explicit confirmation for ambiguous times and timezones, calendar
conflict checks against business hours, idempotent booking writes,
and confirmation and reminder payloads that never send without named
approval.

Standard library only. No external modules, no network calls, no keys.

Live demo: https://mekala27-45.github.io/bookline/

## Who it serves

A front desk that takes appointment calls: a salon, clinic, or service
shop where a missed detail means a double booking or a caller showing
up at the wrong hour. The design treats ambiguity as a question, not a
guess. "Tomorrow at 2" triggers an AM or PM prompt. A time with no
timezone triggers a timezone confirmation before anything is written.
A taken slot returns open alternatives instead of a dead end.

## Run it

```bash
go run ./cmd/bookline demo      # scripted dialogue with conflict recovery
go run ./cmd/bookline eval      # 20 labeled scripted dialogues with metrics
go run ./cmd/bookline chat      # interactive text session on stdin
go run ./cmd/bookline services  # service catalog and business hours
go test ./...                   # full test suite
go test -race ./...             # race detector pass
```

The demo runs on a fixed clock (Monday, December 21, 2026, 9:00 AM
Eastern) so output is deterministic. It shows an ambiguous hour, a
timezone confirmation, a conflict with alternatives, a correction, a
repeated confirmation that does not double book, notification payloads
held for approval, a refused dispatch before approval, and a redacted
transcript.

## What it does

- Dialogue state machine: start, collecting, confirm meridiem, confirm
  timezone, confirm booking, confirm cancel, done, cancelled.
- Slot filling for service, date, time, timezone, contact name, and
  contact channel, in one utterance or one prompt at a time.
- Intents: book, reschedule, cancel, confirm, deny, correct. Bare slot
  answers keep the working intent, so a date answer during a
  reschedule never turns into a new booking.
- Corrections at any point before the write: "actually 3 PM instead",
  "no wait, Thursday instead". Other filled slots survive.
- Calendar store with per service provider calendars, business hours
  (weekdays 9 to 5, Saturday 10 to 2, Sunday closed), overlap checks,
  past time rejection, and nearest open alternatives.
- Idempotency keys on every booking write. Replaying a confirmation
  returns the original booking. Reusing a key with a different request
  is an error.
- Confirmation and reminder payloads (reminder timed 24 hours ahead)
  that start pending approval. Dispatch refuses pending payloads and
  approval requires a named approver.
- Transcript log with email and phone redaction.
- Voice adapter interface: a recognizer and speaker plug in around the
  same dialogue core, with a confidence floor that asks the caller to
  repeat instead of acting on a weak transcript.

## Layout

```text
cmd/bookline/          demo, eval, chat, and services commands
internal/calendar/     services, hours, bookings, conflicts, idempotency
internal/parse/        intent and slot extraction from one utterance
internal/dialogue/     conversation state machine and transcript
internal/notify/       confirmation and reminder payloads, approval gate
internal/voice/        speech recognizer and speaker adapter boundary
internal/eval/         scripted dialogue evaluation with metrics
docs/                  architecture and dialogue behavior notes
examples/              sample dialogues
```

## Evaluation

`go run ./cmd/bookline eval` runs 20 labeled scripted dialogues
against fresh stores on a fixed clock and reports task completion,
slot accuracy, correction recovery, conflict handling, ambiguity
confirmation, and idempotency. Cases cover one shot and slot by slot
booking, ambiguous hours, timezone confirmation and switching,
corrections, conflicts, outside hours, closed days, past times,
reschedule, cancel, denied cancel, repeated confirmation, unknown
openings, phone contacts, and explicit dates.

## Limits

- Parsing is deterministic pattern matching over a known service
  catalog. Free form requests outside the catalog need a prompt back,
  not a guess.
- The calendar store is in memory. Persistence, multi provider
  scheduling, and recurring appointments are roadmap items.
- No speech provider or message transport ships here. The voice and
  notify packages define the interfaces and the safety gates around
  them.
- Weekday rules are explicit: a bare weekday means the next occurrence
  strictly after today, and "next Wednesday" said on a Monday means
  the Wednesday of the following week. Both are documented in
  `docs/dialogue.md`.

## Roadmap

- Persistent store behind the calendar interface.
- Multiple providers per service with load balancing.
- Waitlist offers when a day is fully booked.
- Reminder scheduling worker that dispatches approved payloads at
  their send after time.
