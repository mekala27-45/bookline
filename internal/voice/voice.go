// Package voice defines the speech adapter boundary for bookline. The
// dialogue core is text first. A telephony or speech provider plugs in
// by implementing Recognizer and Speaker; no provider ships here.
package voice

import (
	"errors"
	"strings"

	"github.com/mekala27-45/bookline/internal/dialogue"
)

// Recognizer turns caller audio into text. Confidence is a value from
// 0 to 1 reported by the provider.
type Recognizer interface {
	Transcribe(audio []byte) (text string, confidence float64, err error)
}

// Speaker turns reply text into audio for the caller.
type Speaker interface {
	Synthesize(text string) (audio []byte, err error)
}

// ErrLowConfidence is returned when a transcript is too weak to act on.
// The caller is asked to repeat instead of the system guessing at a
// booking detail.
var ErrLowConfidence = errors.New("transcript confidence below threshold")

// MinConfidence is the default floor for acting on a transcript.
const MinConfidence = 0.6

// Adapter joins a recognizer, a speaker, and one dialogue session.
type Adapter struct {
	Recognizer    Recognizer
	Speaker       Speaker
	Session       *dialogue.Session
	MinConfidence float64
}

// TurnResult carries both text and audio forms of one exchange.
type TurnResult struct {
	Heard      string
	Confidence float64
	Reply      dialogue.Reply
	Audio      []byte
}

// HandleAudio runs one spoken turn: transcribe, gate on confidence,
// advance the dialogue, then synthesize the reply.
func (a *Adapter) HandleAudio(audio []byte) (TurnResult, error) {
	text, confidence, err := a.Recognizer.Transcribe(audio)
	if err != nil {
		return TurnResult{}, err
	}
	floor := a.MinConfidence
	if floor == 0 {
		floor = MinConfidence
	}
	if confidence < floor || strings.TrimSpace(text) == "" {
		replyText := "Sorry, I did not catch that. Could you repeat it?"
		out := TurnResult{
			Heard:      text,
			Confidence: confidence,
			Reply:      dialogue.Reply{Text: replyText, State: a.Session.State()},
		}
		if a.Speaker != nil {
			out.Audio, _ = a.Speaker.Synthesize(replyText)
		}
		return out, ErrLowConfidence
	}
	reply := a.Session.Turn(text)
	out := TurnResult{Heard: text, Confidence: confidence, Reply: reply}
	if a.Speaker != nil {
		out.Audio, err = a.Speaker.Synthesize(reply.Text)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// TextRecognizer treats audio bytes as UTF-8 text. It exists for local
// development and tests so the voice path can run with no provider.
type TextRecognizer struct {
	Confidence float64
}

// Transcribe returns the bytes as text.
func (t TextRecognizer) Transcribe(audio []byte) (string, float64, error) {
	conf := t.Confidence
	if conf == 0 {
		conf = 1
	}
	return string(audio), conf, nil
}

// TextSpeaker returns reply text as bytes.
type TextSpeaker struct{}

// Synthesize returns the text bytes unchanged.
func (TextSpeaker) Synthesize(text string) ([]byte, error) {
	return []byte(text), nil
}
