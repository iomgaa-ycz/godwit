package hook

type Part[T any] struct {
	PluginID string
	Impl     T
}
