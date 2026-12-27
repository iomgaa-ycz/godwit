package admission

import "time"

type Limits struct {
	MaxConcurrency int

	QueueLimit int

	QueueWait time.Duration

	MaxRPM int
}

const (
	CeilingConcurrency = 1000
	CeilingQueueLimit  = 10000
	CeilingQueueWait   = 3600 * time.Second
	CeilingRPM         = 10000
)
