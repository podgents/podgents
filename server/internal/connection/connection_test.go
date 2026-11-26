package connection

import "testing"

func TestMaskedSecretDetection(t *testing.T) {
	cases := map[string]bool{
		"••••••••":       true,
		"********":       true,
		"········":       true,
		"••••":           true,
		"ghp_realsecret": false,
		"••••abc":        false,
		"":               false,
		"***":            false,
	}
	for value, want := range cases {
		if got := IsMaskedSecret(value); got != want {
			t.Errorf("IsMaskedSecret(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestNormalizeConfigDropsSensitiveKeys(t *testing.T) {
	config := normalizeConfig(map[string]any{
		"region":         "cn-north",
		"access_token":   "should-be-dropped",
		"client_secret":  "should-be-dropped",
		"private_key_id": "should-be-dropped",
		"password":       "should-be-dropped",
		"":               "should-be-dropped",
		"timeout":        30,
	})
	if len(config) != 2 {
		t.Fatalf("normalized config = %v, want only non-sensitive keys", config)
	}
	if config["region"] != "cn-north" || config["timeout"] != 30 {
		t.Fatalf("non-sensitive keys must be kept: %v", config)
	}
}

func TestValidateWrite(t *testing.T) {
	valid := Write{Kind: "git", Name: "github-main", Endpoint: "https://github.com"}
	if err := validateWrite(valid); err != nil {
		t.Fatalf("valid connection rejected: %v", err)
	}
	cases := map[string]Write{
		"unknown kind":  {Kind: "ftp", Name: "x"},
		"empty name":    {Kind: "git", Name: "  "},
		"long name":     {Kind: "git", Name: string(make([]rune, 81))},
		"masked secret": {Kind: "git", Name: "x", Secret: "********"},
		"long endpoint": {Kind: "git", Name: "x", Endpoint: string(make([]byte, 2049))},
	}
	for name, input := range cases {
		if err := validateWrite(input); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
}
