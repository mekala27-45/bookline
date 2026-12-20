package voice

import (
	"errors"
	"testing"
	"time"

	"github.com/mekala27-45/bookline/internal/calendar"
	"github.com/mekala27-45/bookline/internal/dialogue"
)

func session() *dialogue.Session {
	loc, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	store := calendar.NewStore(calendar.DefaultServices(), calendar.DefaultHours())
	store.SetClock(func() time.Time { return now })
	return dialogue.NewSession(dialogue.Config{
		Store: store, Now: func() time.Time { return now }, SessionID: "voice",
	})
}

func TestVoiceTurnBooks(t *testing.T) {
	a := Adapter{Recognizer: TextRecognizer{}, Speaker: TextSpeaker{}, Session: session()}
	out, err := a.HandleAudio([]byte("Book a haircut tomorrow at 2 PM Eastern. My name is Sam Lee, email sam@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Reply.State != dialogue.StateConfirmBooking || len(out.Audio) == 0 {
		t.Fatalf("voice reply %+v", out.Reply)
	}
	out, err = a.HandleAudio([]byte("yes"))
	if err != nil || out.Reply.State != dialogue.StateDone {
		t.Fatalf("voice confirm %+v %v", out.Reply, err)
	}
}

func TestLowConfidenceAsksToRepeat(t *testing.T) {
	s := session()
	a := Adapter{Recognizer: TextRecognizer{Confidence: 0.3}, Speaker: TextSpeaker{}, Session: s}
	out, err := a.HandleAudio([]byte("book a haircut tomorrow"))
	if !errors.Is(err, ErrLowConfidence) {
		t.Fatalf("err %v", err)
	}
	if s.State() != dialogue.StateStart {
		t.Fatalf("low confidence advanced the dialogue to %s", s.State())
	}
	if out.Reply.Text == "" {
		t.Fatal("repeat prompt missing")
	}
}
