package probehttp

import "fmt"

type TransportError struct {
	Cause error
}

func (err *TransportError) Error() string { return err.Cause.Error() }

func (err *TransportError) Unwrap() error { return err.Cause }

type StatusError struct {
	Code     int
	Resource string
	Cause    error
}

func (err *StatusError) Error() string {
	if err.Cause != nil {
		return fmt.Sprintf("HTTP %d from %s: %v", err.Code, err.Resource, err.Cause)
	}
	return fmt.Sprintf("HTTP %d from %s", err.Code, err.Resource)
}

func (err *StatusError) Unwrap() error { return err.Cause }
