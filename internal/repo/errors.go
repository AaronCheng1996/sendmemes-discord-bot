package repo

import "errors"

// ErrUnsatisfiableRange is returned by MediaSource.OpenMedia when the requested
// byte range lies outside the file. The proxy answers it with 416, which is
// what a video element expects when it probes past the end.
var ErrUnsatisfiableRange = errors.New("requested range not satisfiable")

// ErrSourceAuth marks a media source error caused by rejected or missing
// credentials, as opposed to a network blip. The alerts use case reports it
// on its own, because no retry fixes it: someone has to log in again.
var ErrSourceAuth = errors.New("media source rejected the credentials")
