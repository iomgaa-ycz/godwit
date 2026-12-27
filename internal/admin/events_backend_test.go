package admin

import "github.com/iomgaa-ycz/godwit/internal/ledgerapi"

func (*backend) HostEvidence() ledgerapi.HostEvidence { return ledgerapi.HostEvidence{} }

type eventsBackend struct {
	*callsBackend
	evidence ledgerapi.HostEvidence
}

func (b *eventsBackend) HostEvidence() ledgerapi.HostEvidence { return b.evidence }
