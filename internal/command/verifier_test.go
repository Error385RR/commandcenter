package command

import "testing"

func TestCommandVerifier(t *testing.T) {
	command := Command{
		Domain:    "system",
		Operation: "status",
	}
	valid, err := CommandVerifier(command)
	if !valid {
		t.Errorf("Invalid Arg, %v", err)
	}
	if err != nil {
		t.Errorf("UError %v", err)
	}
}
func TestCommandVerifierMissingDomain(t *testing.T) {

	command := Command{
		Operation: "status",
	}

	valid, err := CommandVerifier(command)

	if valid {
		t.Error("expected invalid command")
	}

	if err == nil {
		t.Error("expected an error for missing domain")
	}
}

func TestCommandVerifierMissingOperationKey(t *testing.T) {
	command := Command{
		Domain:    "system",
		Operation: "status",
		Options: map[string]string{
			"": "windows-main",
		},
	}
	valid, err := CommandVerifier(command)
	if valid {
		t.Errorf("expected invalid options")
	}
	if err == nil {
		t.Error("expected an error for missing key")
	}
}

func TestCommandVerifierMissingOperationValue(t *testing.T) {
	command := Command{
		Domain:    "system",
		Operation: "status",
		Options: map[string]string{
			"device": "",
		},
	}
	valid, err := CommandVerifier(command)
	if valid {
		t.Errorf("expected invalid options")
	}
	if err == nil {
		t.Errorf("expected an error for missing key value")
	}
}
