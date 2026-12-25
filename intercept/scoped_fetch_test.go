package intercept

import (
	"slices"
	"testing"
)

// Only the url of a ScopedFetch is contacted, so only its host needs a baseline
// and a lease; a host in the body is data.
func TestScopedFetchStatefulClass(t *testing.T) {
	for method, want := range map[string]bool{"": false, "GET": false, "post": true, "DELETE": true} {
		input := []byte(`{"method":"` + method + `","url":"https://app.example.com/a","body":"curl -X POST http://other.example.com/"}`)
		hosts, mutating := ClassifyHTTPAction(ScopedFetchTool, input, "", "")
		if !slices.Equal(hosts, []string{"app.example.com"}) || mutating != want {
			t.Errorf("%q: hosts %v, mutating %t", method, hosts, mutating)
		}
	}
}
