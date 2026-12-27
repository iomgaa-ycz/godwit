package account

type Scope struct {
	IDs       map[string]struct{}
	Unreached map[string]struct{}
}

func (s *Scope) Admits(id, adapter string) bool {
	if s == nil {
		return true
	}
	if _, out := s.Unreached[adapter]; out {
		return false
	}
	_, in := s.IDs[id]
	return in || s.IDs == nil
}
