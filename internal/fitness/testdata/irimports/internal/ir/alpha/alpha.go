package alpha

import (
	"example.com/irimports/internal/ir/alpha/part"
	"example.com/irimports/internal/kernel/contract"
	"example.com/irimports/plugins/upstream/fake"
)

const Name = part.Name + contract.Name + fake.Name
