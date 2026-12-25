package traffic

import "net/url"

// SetOwnerGate makes the recording proxy ask fn before it forwards a request or
// opens a tunnel for an attributed connection. owner is the task id the exchange
// would be recorded under. A reason other than "" is answered to the client; the
// request is neither sent nor recorded. fn runs on the request path. nil removes
// it.
func (t *Traffic) SetOwnerGate(fn func(owner string, u *url.URL) string) {
	if fn == nil {
		t.ownerGate.Store(nil)
		return
	}
	t.ownerGate.Store(&fn)
}

func (t *Traffic) ownerRefusal(owner string, u *url.URL) string {
	fn := t.ownerGate.Load()
	if fn == nil || owner == "" || u == nil {
		return ""
	}
	return (*fn)(owner, u)
}
