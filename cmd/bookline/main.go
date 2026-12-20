// Command bookline runs the appointment booking dialogue core from a
// terminal: a scripted demo, the evaluation suite, an interactive text
// session, and the service catalog.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
	"github.com/mekala27-45/bookline/internal/dialogue"
	"github.com/mekala27-45/bookline/internal/eval"
	"github.com/mekala27-45/bookline/internal/notify"
)

func main() {
	cmd := "demo"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "demo":
		demo()
	case "eval":
		rep := eval.Run(eval.Cases())
		fmt.Print(rep.String())
		if rep.TaskCompletion < 1 {
			os.Exit(1)
		}
	case "chat":
		chat()
	case "services":
		services()
	default:
		fmt.Fprintf(os.Stderr, "usage: bookline [demo|eval|chat|services]\n")
		os.Exit(2)
	}
}

func newSession(id string, now time.Time) (*dialogue.Session, *calendar.Store, *notify.Queue) {
	store := calendar.NewStore(calendar.DefaultServices(), calendar.DefaultHours())
	store.SetClock(func() time.Time { return now })
	queue := notify.NewQueue()
	queue.SetClock(func() time.Time { return now })
	session := dialogue.NewSession(dialogue.Config{
		Store: store, Queue: queue,
		Now:       func() time.Time { return now },
		SessionID: id,
	})
	return session, store, queue
}

func demo() {
	now := eval.BaseNow()
	session, store, queue := newSession("demo", now)

	// Seed a taken slot so the demo shows conflict recovery.
	loc := now.Location()
	_, _, err := store.Book(calendar.Request{
		ServiceID:      "haircut",
		Start:          time.Date(2026, 12, 22, 14, 0, 0, 0, loc),
		ContactName:    "Existing Caller",
		ContactChannel: "existing@example.com",
		IdempotencyKey: "demo-seed",
	})
	if err != nil {
		panic(err)
	}

	fmt.Println("bookline demo, fixed clock Monday, December 21, 2026, 9:00 AM Eastern")
	fmt.Println("agent:", session.Greeting().Text)
	script := []string{
		"Hi, I want to book a haircut tomorrow at 2",
		"PM",
		"my name is Sam Lee, email sam@example.com",
		"yes",
		"2:30 PM",
		"actually make it 3 PM instead",
		"yes",
		"yes",
	}
	for _, line := range script {
		fmt.Println("caller:", line)
		reply := session.Turn(line)
		fmt.Println("agent:", reply.Text)
	}

	fmt.Printf("active bookings: %d, total writes: %d\n", store.ActiveCount(), store.Count())
	fmt.Println("notification payloads, all pending approval:")
	for _, p := range queue.List() {
		fmt.Printf("- %s %s to %s, status %s, send after %s\n",
			p.ID, p.Kind, p.To, p.Status, p.SendAfter.Format("January 2, 3:04 PM MST"))
		fmt.Printf("  subject: %s\n", p.Subject)
	}

	// The approval gate refuses dispatch before approval, then a named
	// approver releases the confirmation to a recording sender. No
	// network transport is involved.
	sender := &notify.RecordingSender{}
	first := queue.List()[0]
	if _, err := queue.Dispatch(first.ID, sender); err != nil {
		fmt.Println("dispatch before approval refused:", err)
	}
	if _, err := queue.Approve(first.ID, "front desk"); err != nil {
		panic(err)
	}
	if _, err := queue.Dispatch(first.ID, sender); err != nil {
		panic(err)
	}
	fmt.Printf("after named approval: %d payload dispatched to recording sender\n", len(sender.Sent))

	fmt.Println("redacted transcript:")
	for _, t := range session.Transcript() {
		fmt.Printf("%s: %s\n", t.Speaker, t.Text)
	}
}

func chat() {
	now := time.Now()
	session, _, _ := newSession("chat", now)
	fmt.Println("agent:", session.Greeting().Text)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		reply := session.Turn(line)
		fmt.Println("agent:", reply.Text)
		if reply.State == dialogue.StateDone || reply.State == dialogue.StateCancelled {
			return
		}
	}
}

func services() {
	store := calendar.NewStore(calendar.DefaultServices(), calendar.DefaultHours())
	for _, svc := range store.Services() {
		fmt.Printf("%s: %s, %d minutes\n", svc.ID, svc.Name, int(svc.Duration.Minutes()))
	}
	fmt.Println("hours:", store.HoursText())
}
