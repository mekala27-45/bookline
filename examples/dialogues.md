# Sample dialogues

Transcripts from the dialogue core on a fixed clock: Monday,
December 21, 2026, 9:00 AM Eastern. Run `go run ./cmd/bookline demo`
for the first one live, or `go run ./cmd/bookline chat` to type your
own turns.

## Ambiguous hour, conflict, correction

```text
caller: Hi, I want to book a haircut tomorrow at 2
agent: Is that 2 AM or 2 PM?
caller: PM
agent: What name should the booking be under?
caller: my name is Sam Lee, email sam@example.com
agent: I have that time in Eastern time. Is that the right timezone?
caller: yes
agent: Tuesday, December 22 at 2:00 PM EST is already booked for
       haircut. Open times that day include 1:00 PM, 1:30 PM,
       2:30 PM. Which works?
caller: 2:30 PM
agent: Please confirm: haircut on Tuesday, December 22 at 2:30 PM EST
       for Sam Lee, confirmation to sam@example.com. Say yes to book.
caller: actually make it 3 PM instead
agent: Please confirm: haircut on Tuesday, December 22 at 3:00 PM EST
       for Sam Lee, confirmation to sam@example.com. Say yes to book.
caller: yes
agent: Booked. Haircut on Tuesday, December 22 at 3:00 PM EST for
       Sam Lee. Booking reference BK-0002.
```

## Slot by slot

```text
caller: I need an appointment
agent: Which service? Options are haircut, dental cleaning,
       consultation, physical therapy, oil change.
caller: dental cleaning
agent: What date for the dental cleaning?
caller: Wednesday
agent: What time on Wednesday, December 23?
caller: 10 AM
agent: What name should the booking be under?
caller: my name is Priya Nair
agent: What email or phone number should the confirmation go to?
caller: priya@example.com
agent: I have that time in Eastern time. Is that the right timezone?
caller: yes
agent: Please confirm: dental cleaning on Wednesday, December 23 at
       10:00 AM EST for Priya Nair, confirmation to
       priya@example.com. Say yes to book.
caller: yes
agent: Booked. Dental cleaning on Wednesday, December 23 at
       10:00 AM EST for Priya Nair. Booking reference BK-0001.
```

## Reschedule, then cancel

```text
caller: I need to reschedule booking BK-0001
agent: Booking BK-0001 is consultation on Tuesday, December 22 at
       10:00 AM EST. What new date works?
caller: Thursday at 3 PM Eastern
agent: Move booking BK-0001, consultation, to Thursday, December 24
       at 3:00 PM EST? Say yes to confirm.
caller: yes
agent: Done. Booking BK-0001, consultation, is moved to Thursday,
       December 24 at 3:00 PM EST.

caller: Cancel my appointment, email priya@example.com
agent: I found booking BK-0001, dental cleaning on Wednesday,
       December 23 at 10:00 AM EST for Priya Nair. Should I cancel
       it?
caller: yes
agent: Cancelled. Booking BK-0001, dental cleaning on Wednesday,
       December 23 at 10:00 AM EST, is cancelled.
```

Confirmation, reminder, and cancellation messages from these flows
are payloads pending approval. They are listed by the demo and send
only after a named approver releases them.
