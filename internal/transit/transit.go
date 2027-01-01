package transit

import (
	"context"
	"errors"
	"net/url"
)

// Request contains the validated parameters of one transit API operation.
type Request struct {
	Resource string
	ID       string
	Query    url.Values
}

// Source supplies normalized transit data, not a transport-specific wire format.
type Source interface {
	Query(context.Context, Request) (any, error)
}

var (
	ErrNotFound    = errors.New("transit resource not found")
	ErrUnavailable = errors.New("transit source unavailable")
)
