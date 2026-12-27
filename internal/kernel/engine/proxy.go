package engine

func (e *Engine) CurrentProxy() string { return e.opts.Load().Proxy }
