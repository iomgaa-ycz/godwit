package authapi

import "context"

const ServiceName = "auth.keys"

type KeyInfo struct {
	ID        string
	Projects  []string
	DirectKey bool
	NoProject string
}

type KeyLister interface {
	ListKeys(ctx context.Context) ([]KeyInfo, error)
}
