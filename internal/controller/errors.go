/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import "fmt"

// ConditionError is implemented by errors that carry a condition reason.
type ConditionError interface {
	error
	ConditionReason() string
}

// ValidationError means the user must change the spec. The controller records
// the condition and does not retry until the generation changes.
type ValidationError struct {
	Reason  string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func (e *ValidationError) ConditionReason() string { return e.Reason }

// NewValidationError builds a terminal validation error.
func NewValidationError(reason, format string, args ...any) *ValidationError {
	return &ValidationError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// TransientError means the condition may resolve on retry (remote API,
// capacity, network). Returning it lets controller-runtime back off.
type TransientError struct {
	Reason  string
	Message string
	Cause   error
}

func (e *TransientError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func (e *TransientError) Unwrap() error { return e.Cause }

func (e *TransientError) ConditionReason() string { return e.Reason }

// NewTransientError builds a retryable error without a cause.
func NewTransientError(reason, format string, args ...any) *TransientError {
	return &TransientError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// NewTransientErrorWithCause builds a retryable error wrapping a cause.
func NewTransientErrorWithCause(reason string, cause error, format string, args ...any) *TransientError {
	return &TransientError{Reason: reason, Message: fmt.Sprintf(format, args...), Cause: cause}
}

// AsConditionError extracts a ConditionError from an error chain.
func AsConditionError(err error) (ConditionError, bool) {
	for err != nil {
		if ce, ok := err.(ConditionError); ok {
			return ce, true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			break
		}
		err = u.Unwrap()
	}
	return nil, false
}
