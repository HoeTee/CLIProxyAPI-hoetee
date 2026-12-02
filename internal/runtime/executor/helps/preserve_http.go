package helps

import "net/http"

// WithoutRedirects preserves the provider's original HTTP status and body.
// Clone the shared transport client rather than mutating its runtime settings.
func WithoutRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copyClient
}
