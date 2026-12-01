package task

// Outcome is the terminal classification of one attempt.
type Outcome string

const (
	// OutcomeSucceeded means the run produced a commit.
	OutcomeSucceeded Outcome = "Succeeded"
	// OutcomeNoChanges means the run finished cleanly without touching a file.
	OutcomeNoChanges Outcome = "NoChanges"
	// OutcomeTimedOut means the platform's budget expired first.
	OutcomeTimedOut Outcome = "TimedOut"
	// OutcomeModelUnavailable means the provider rejected the model.
	OutcomeModelUnavailable Outcome = "ModelUnavailable"
	// OutcomeAgentFailed covers every other non-zero run.
	OutcomeAgentFailed Outcome = "AgentFailed"
	// OutcomeInvalid means the task itself could not start: the change is not
	// in the checkout.
	OutcomeInvalid Outcome = "Invalid"
)

// Terminal reports whether an outcome ends the attempt for good.
func (o Outcome) Terminal() bool {
	switch o {
	case OutcomeSucceeded, OutcomeNoChanges, OutcomeTimedOut,
		OutcomeModelUnavailable, OutcomeAgentFailed, OutcomeInvalid:
		return true
	}
	return false
}

// Classify turns a result document into an outcome. The precedence is fixed:
// the platform's timeout wins, then a clean run (with or without a commit), then
// the supervisor's structured failure kind.
func Classify(r Result) Outcome {
	switch {
	case r.TimedOut:
		return OutcomeTimedOut
	case r.ExitCode == 0 && r.Commit == "":
		return OutcomeNoChanges
	case r.ExitCode == 0:
		return OutcomeSucceeded
	case r.FailureKind == FailureModelUnavailable:
		return OutcomeModelUnavailable
	case r.FailureKind == FailureMissingChange:
		return OutcomeInvalid
	default:
		return OutcomeAgentFailed
	}
}
