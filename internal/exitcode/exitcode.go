// Package exitcode defines FaktriOS CLI exit codes and typed error wrapping.
package exitcode

import "errors"

// CLI exit codes specified in docs/spec/06-cli-and-web-ui.md.
const (
	OK       = 0
	Runtime  = 1
	Manifest = 2
	Contract = 3
	Auth     = 4
	Budget   = 5
)

// Error attaches a CLI exit code to an error.
type Error struct {
	Code int
	Err  error
}

func (e *Error) Error() string {
	return e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

// Wrap returns an Error carrying code, or nil if err is nil.
func Wrap(code int, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Code: code, Err: err}
}

// Code extracts the exit code associated with err, defaulting to Runtime (1)
// for non-nil errors without an explicit code.
func Code(err error) int {
	if err == nil {
		return OK
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return Runtime
}
