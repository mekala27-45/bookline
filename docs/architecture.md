# Architecture

bookline splits a booking call into five packages with one direction
of dependency. The dialogue core never talks to a network, a speech
provider, or a message transport.

```text
voice adapter --> dialogue --> parse
                     |    \--> calendar
                     \-------> notify
eval --> dialogue + calendar + notify (fresh store per case)
cmd/bookline --> all of the above
```

## calendar

Owns services, business hours, and bookings. Each service maps to one
provider calendar, so overlap checks are per service. Writes require
an idempotency key:

- Same key, same request fingerprint: return the original booking,
  write nothing.
- Same key, different fingerprint: error. A key is never recycled for
  a different appointment.
- Validation order: past time, business hours, then overlap. The
  caller gets the most specific recovery prompt available.

The store is mutex guarded. Concurrent attempts at the same slot
produce exactly one winner, covered by a race test. Reschedule runs
the same validation with the moving booking excluded from its own
conflict check. Cancel frees the slot and is safe to repeat.

## parse

Turns one utterance into an intent plus slot values. Deterministic
patterns only: service aliases with longest match wins, relative and
explicit dates, 12 hour and 24 hour times, timezone names and codes,
email and phone contacts, booking references, and correction markers.

Two parse decisions carry the safety story:

- A time with no AM or PM marker is flagged ambiguous. The value is
  kept, the guess is not made.
- `ExplicitIntent` records whether the utterance carried an intent
  verb. Bare slot answers leave it false, which lets the dialogue keep
  a reschedule intent alive across date and time answers. The
  evaluation suite caught the failure mode here: without the flag, a
  date answer during a reschedule silently became a new booking.

## dialogue

The state machine. States: start, collecting, confirm meridiem,
confirm timezone, confirm booking, confirm cancel, done, cancelled.

Slot order for booking: service, date, time, meridiem if ambiguous,
contact name, contact channel, timezone confirmation, slot
validation, final confirmation, write. Validation failure clears only
the bad slot and replies with open alternatives, so a conflict costs
the caller one answer, not the whole call.

The write happens in exactly one place per intent, after an explicit
yes in a confirmation state. The idempotency key combines session,
service, start time, and contact channel, so a repeated yes replays
the same booking.

Every turn is logged with email and phone redaction before storage.

## notify

Builds confirmation and reminder payloads at booking time. Payloads
start pending approval. `Dispatch` is the only send path and it
refuses pending payloads. `Approve` requires a non empty approver
name, so every sent message has an owner. A recording sender ships
for the demo and tests; real transport is supplied by the caller.

## voice

`Recognizer` and `Speaker` interfaces plus an adapter that runs one
spoken turn through the dialogue. Transcripts below the confidence
floor (0.6 by default) get a repeat prompt and do not advance the
dialogue. A text recognizer and speaker ship for local development so
the voice path runs with no provider.

## eval

Twenty labeled scripted dialogues, each against a fresh store on a
fixed clock (Monday, December 21, 2026, 9:00 AM Eastern). Metrics are
computed from outcomes: task completion, slot accuracy, correction
recovery, conflict handling, ambiguity confirmation, and idempotency.
The eval command exits non zero when task completion drops below 1,
so continuous integration treats dialogue regressions as build
failures.
