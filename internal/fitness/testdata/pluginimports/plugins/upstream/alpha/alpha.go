package alpha

import (
	"example.com/pluginimports/plugins/ingress/beta"
	"example.com/pluginimports/plugins/upstream/alpha/wire"
)

const Name = wire.Name + beta.Name
