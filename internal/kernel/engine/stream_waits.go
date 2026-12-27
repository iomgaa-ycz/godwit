package engine

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type streamWaits struct {
	first, gap time.Duration
}

func effectiveStreamWaits(d contract.GovernanceDefaults, o account.WatchdogWaits) streamWaits {
	layer := func(kind, override time.Duration) time.Duration {
		if kind == 0 {
			return 0
		}
		if override > 0 {
			return override
		}
		return kind
	}
	return streamWaits{first: layer(d.FirstEventTimeout, o.FirstEvent), gap: layer(d.EventGapTimeout, o.EventGap)}
}
