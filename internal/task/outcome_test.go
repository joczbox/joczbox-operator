package task

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		result Result
		want   Outcome
	}{
		{
			name:   "timeout wins over everything",
			result: Result{ExitCode: 124, TimedOut: true, FailureKind: FailureAgent},
			want:   OutcomeTimedOut,
		},
		{
			name:   "clean run with a commit",
			result: Result{ExitCode: 0, FailureKind: FailureNone, Commit: "0123456789abcdef0123456789abcdef01234567"},
			want:   OutcomeSucceeded,
		},
		{
			name:   "clean run without a commit",
			result: Result{ExitCode: 0, FailureKind: FailureNone},
			want:   OutcomeNoChanges,
		},
		{
			name:   "model unavailable",
			result: Result{ExitCode: 1, FailureKind: FailureModelUnavailable},
			want:   OutcomeModelUnavailable,
		},
		{
			name:   "missing change is invalid",
			result: Result{ExitCode: 1, FailureKind: FailureMissingChange},
			want:   OutcomeInvalid,
		},
		{
			name:   "agent failure",
			result: Result{ExitCode: 1, FailureKind: FailureAgent},
			want:   OutcomeAgentFailed,
		},
		{
			name:   "non-zero without a kind defaults to agent failure",
			result: Result{ExitCode: 2},
			want:   OutcomeAgentFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.result)
			if got != tc.want {
				t.Fatalf("Classify = %q, want %q", got, tc.want)
			}
			if !got.Terminal() {
				t.Fatalf("%q should be terminal", got)
			}
		})
	}
}
