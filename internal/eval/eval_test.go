package eval

import "testing"

func TestScriptedDialogues(t *testing.T) {
	rep := Run(Cases())
	if rep.Cases < 15 {
		t.Fatalf("cases %d, want at least 15", rep.Cases)
	}
	for _, res := range rep.Results {
		if !res.Completed {
			t.Errorf("case %q failed: %s", res.Name, res.Detail)
		}
	}
	if rep.TaskCompletion != 1 || rep.SlotAccuracy != 1 {
		t.Fatalf("completion %.3f slot accuracy %.3f", rep.TaskCompletion, rep.SlotAccuracy)
	}
	if rep.CorrectionRecovery != 1 || rep.ConflictHandling != 1 {
		t.Fatalf("correction %.3f conflict %.3f", rep.CorrectionRecovery, rep.ConflictHandling)
	}
	if rep.AmbiguityConfirm != 1 || rep.Idempotency != 1 {
		t.Fatalf("ambiguity %.3f idempotency %.3f", rep.AmbiguityConfirm, rep.Idempotency)
	}
}
