package gatewayapp

import "testing"

func TestValidateListenAddressRequiresExplicitRemoteFlag(t *testing.T) {
	if err := ValidateListenAddress("0.0.0.0:8787", false); err == nil {
		t.Fatal("wildcard listener was accepted without explicit flag")
	}
	if err := ValidateListenAddress("0.0.0.0:8787", true); err != nil {
		t.Fatalf("explicit remote listener: %v", err)
	}
	if err := ValidateListenAddress("127.0.0.1:8787", false); err != nil {
		t.Fatalf("loopback listener: %v", err)
	}
	if err := ValidateListenAddress("missing-port", true); err == nil {
		t.Fatal("malformed listener was accepted")
	}
}

func TestIsLoopbackAddress(t *testing.T) {
	for _, address := range []string{"127.0.0.1:8787", "[::1]:8787", "localhost:8787"} {
		if !isLoopbackAddress(address) {
			t.Errorf("%q should be loopback", address)
		}
	}
	for _, address := range []string{":8787", "0.0.0.0:8787", "192.0.2.10:8787", "bad-address"} {
		if isLoopbackAddress(address) {
			t.Errorf("%q should not be loopback", address)
		}
	}
}
