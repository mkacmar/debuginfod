package debuginfod

import "errors"

// ErrNotFound is returned when every configured server reported the artifact missing (404 or 410).
var ErrNotFound = errors.New("debuginfod: artifact not found")

// ErrInconclusive matches the error returned when no server served the artifact and at least one could not answer, so the artifact may exist.
var ErrInconclusive = errors.New("debuginfod: result inconclusive")
