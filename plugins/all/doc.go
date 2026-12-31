package all

//nolint:revive
import (
	_ "github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	_ "github.com/iomgaa-ycz/godwit/plugins/auth/storekeys"

	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/anthropicmessages"

	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"

	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/openairesponses"

	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"

	_ "github.com/iomgaa-ycz/godwit/plugins/kind/chat"

	_ "github.com/iomgaa-ycz/godwit/plugins/kind/systemone"

	_ "github.com/iomgaa-ycz/godwit/plugins/meter/budgets"
	_ "github.com/iomgaa-ycz/godwit/plugins/meter/pricing"

	_ "github.com/iomgaa-ycz/godwit/plugins/observer/ledger"

	_ "github.com/iomgaa-ycz/godwit/plugins/policy/experiment"
	_ "github.com/iomgaa-ycz/godwit/plugins/policy/online"

	_ "github.com/iomgaa-ycz/godwit/plugins/store/file"

	_ "github.com/iomgaa-ycz/godwit/plugins/strategy/ordered"

	_ "github.com/iomgaa-ycz/godwit/plugins/strategy/smart"

	_ "github.com/iomgaa-ycz/godwit/plugins/strategy/weighted"

	_ "github.com/iomgaa-ycz/godwit/plugins/translate/chatanthropic"

	_ "github.com/iomgaa-ycz/godwit/plugins/translate/chatresponses"

	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/codex"

	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"

	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"

	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)
