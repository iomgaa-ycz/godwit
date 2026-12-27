package contract

import "net/http"

type Undo func()

type Registry interface {
	Kind(name string, k Kind) (Undo, error)
	Upstream(name string, u Upstream) (Undo, error)
	Strategy(name string, s Strategy) (Undo, error)

	Policy(name string, p Policy) (Undo, error)
	Ingress(route Route, in Ingress) (Undo, error)
	API(route Route, h http.Handler) (Undo, error)
	Translator(from, to string, t Translator) (Undo, error)
	Cache(c Cache) (Undo, error)
	Store(s Store) (Undo, error)
	Auth(pluginID string, a Auth) (Undo, error)
	Transform(pluginID string, t Transform) (Undo, error)
	Meter(pluginID string, m Meter) (Undo, error)
	Observer(pluginID string, o Observer) (Undo, error)
	RecordObserver(pluginID string, o RecordObserver) (Undo, error)
	Sink(pluginID string, s Sink) (Undo, error)
}
