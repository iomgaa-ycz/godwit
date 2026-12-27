package admission

import "time"

type Stage string

const (
	StageQueue Stage = "admission"
	StageRPM   Stage = "rpm"
)

type Notice struct {
	Stage Stage
	Begin bool
	Start time.Time
	Wait  time.Duration

	Account string
}

type Timing struct {
	QueueStart time.Time
	QueueWait  time.Duration
	RPMStart   time.Time
	RPMWait    time.Duration
	Notify     func(Notice)
}

func (t *Timing) notify(n Notice) {
	if t.Notify != nil {
		t.Notify(n)
	}
}
