package domain

import (
	"strings"
	"testing"
)

func TestDiagnosticReasonsOmitSubscriberAddressesAndCredentials(t *testing.T) {
	input := "HTTP 403 https://user:password@example.com/click/recipient-token?key=tracking token=private username=reader@example.com Bearer api-secret AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	got := SafeDiagnostic(input)
	for _, secret := range []string{"password", "recipient-token", "tracking", "private", "reader@example.com", "api-secret", "AAAAAAAA"} {
		if strings.Contains(got, secret) {
			t.Errorf("diagnostic retained %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "HTTP 403") {
		t.Fatal("useful diagnostic removed")
	}
}
