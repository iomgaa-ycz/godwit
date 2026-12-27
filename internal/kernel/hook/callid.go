package hook

import (
	"strconv"
	"sync"
	"time"
)

type CallIDs struct {
	mu   sync.Mutex
	last int64
}

func (c *CallIDs) Next(now time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == 0 {
		c.last = now.UnixMilli()
	}
	c.last++
	return strconv.FormatInt(c.last, 10)
}
