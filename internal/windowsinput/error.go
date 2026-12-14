package windowsinput

import "errors"

// Error preserves the owning input failure code and stage across adapters.
type Error struct {
	Code  string
	Stage string
	Cause error
}

func (e *Error) Error() string {
	if e == nil || e.Cause == nil {
		return "Windows input failed"
	}
	return e.Cause.Error()
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// FindReleaseFailure searches all branches of an error. A primary input
// failure can precede a failed release joined during compensation.
func FindReleaseFailure(err error) *Error {
	for ; err != nil; err = errors.Unwrap(err) {
		switch e := err.(type) {
		case *Error:
			if e != nil && e.Code == "INPUT_RELEASE_FAILED" {
				return e
			}
		case interface{ Unwrap() []error }:
			for _, child := range e.Unwrap() {
				if release := FindReleaseFailure(child); release != nil {
					return release
				}
			}
		}
	}
	return nil
}
