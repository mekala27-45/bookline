# Dialogue behavior

Rules the conversation follows, in the order a caller meets them.

## Ambiguity is a question

- "Tomorrow at 2" asks "Is that 2 AM or 2 PM?" Nothing is booked
  until the caller answers. Morning, afternoon, and evening also
  answer the question.
- A time with no timezone asks for explicit confirmation of the
  default zone before the final summary. Answering with another zone
  name switches the zone. Answering no asks which zone to use.
- A 24 hour clock value such as 14:30 is unambiguous and skips the
  meridiem question.

## Dates

- Today, tomorrow, and day after tomorrow anchor to the session clock.
- A bare weekday means the next occurrence strictly after today. On a
  Monday, "Monday" means the Monday of next week.
- "Next Wednesday" said on a Monday means the Wednesday of the
  following week. When the weekday is already behind in the current
  week, "next" and the bare form land on the same day.
- Explicit dates work as ISO form (2026-12-29) and month form
  (December 29). A month form date already past this year rolls to
  next year.

## Corrections

Correction markers (actually, instead, make it, no wait) update the
named slot and re-issue the confirmation summary. Service, date,
time, and contact slots can all be corrected before the write.
Saying no at the confirmation summary keeps every slot and asks what
should change.

## Conflicts and closed hours

A taken slot, a time outside business hours, a closed day, and a past
time each return a specific explanation plus open alternatives for
that day when they exist. Only the rejected slot is cleared. Name,
contact, service, and timezone survive recovery.

Business hours: Monday to Friday 9 AM to 5 PM, Saturday 10 AM to
2 PM, Sunday closed. The full appointment must fit inside hours, so a
60 minute service cannot start 30 minutes before close.

## Reschedule and cancel

Both need a booking reference (BK-0001 form) or the contact email or
phone on the booking. With several active bookings for one contact,
naming the service picks the matching one; otherwise the earliest is
offered for confirmation first. Cancel always asks for confirmation.
Reschedule keeps the original service and contact and validates the
new slot with the same rules as a fresh booking.

## Writes and messages

- No write happens without an explicit yes in a confirmation state.
- Booking writes carry an idempotency key. A repeated yes after
  completion reports the existing booking instead of writing again.
- Confirmation, reminder, and cancellation messages are payloads
  pending approval. They send only after a named approver approves
  them, through a sender the caller supplies.
- Transcripts redact email addresses and phone numbers before
  storage.
