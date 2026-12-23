package settings

import "testing"

func TestSettingsRolesValid(t *testing.T) {
	cases := map[string]string{
		"legacy no roles": `{"other": 1}`,
		"empty object":    `{}`,
		"roles null":      `{"roles": null}`,
		"partial":         `{"roles": {"supervisor": {"model": "opus"}}}`,
		"full": `{"roles": {"supervisor": {"model": "opus", "effort": "max", "thinking": true},` +
			`"scout": {"model": "sonnet", "effort": "medium", "thinking": false},` +
			`"executor": {"model": "sonnet"}, "reviewer": {"model": "haiku", "effort": ""},` +
			`"utility": {"model": "haiku", "effort": "xhigh"}}}`,
		"null binding": `{"roles": {"supervisor": null, "utility": {"model": "haiku", "effort": "low"}}}`,
		"empty model inherits": `{"roles": {"supervisor": {"model": "", "effort": "high"},` +
			`"scout": {"model": ""}, "executor": {"model": "", "thinking": false}}}`,
	}
	for name, body := range cases {
		if err := validateSettings([]byte(body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSettingsRolesInvalid(t *testing.T) {
	cases := map[string]string{
		"not an object":      `[]`,
		"roles not object":   `{"roles": []}`,
		"unknown role":       `{"roles": {"boss": {"model": "opus"}}}`,
		"legacy role main":   `{"roles": {"main": {"model": "opus"}}}`,
		"unknown field":      `{"roles": {"supervisor": {"model": "opus", "temperature": 1}}}`,
		"binding not object": `{"roles": {"supervisor": "opus"}}`,
		"model not text":     `{"roles": {"supervisor": {"model": 5}}}`,
		"bad effort":         `{"roles": {"supervisor": {"model": "opus", "effort": "huge"}}}`,
		"effort not text":    `{"roles": {"supervisor": {"model": "opus", "effort": 3}}}`,
		"thinking not bool":  `{"roles": {"supervisor": {"model": "opus", "thinking": "yes"}}}`,
	}
	for name, body := range cases {
		if err := validateSettings([]byte(body)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestModesRolesValid(t *testing.T) {
	body := `[{"id": "a"}, {"id": "b", "roles": null},` +
		`{"id": "c", "roles": {"supervisor": {"model": "opus", "effort": "high", "thinking": true}, "scout": null}},` +
		`{"id": "d", "roles": {"executor": {"model": "", "effort": ""}}}]`
	if err := validateModes([]byte(body)); err != nil {
		t.Fatal(err)
	}
}

func TestModesRolesInvalid(t *testing.T) {
	cases := map[string]string{
		"roles not object":   `[{"id": "a", "roles": "opus"}]`,
		"unknown role":       `[{"id": "a", "roles": {"boss": null}}]`,
		"legacy role helper": `[{"id": "a", "roles": {"helper": {"model": "opus"}}}]`,
		"unknown field":      `[{"id": "a", "roles": {"supervisor": {"model": "opus", "x": 1}}}]`,
		"model not text":     `[{"id": "a", "roles": {"supervisor": {"model": true}}}]`,
		"bad effort":         `[{"id": "a", "roles": {"supervisor": {"model": "opus", "effort": "none"}}}]`,
		"thinking not bool":  `[{"id": "a", "roles": {"supervisor": {"model": "opus", "thinking": 1}}}]`,
	}
	for name, body := range cases {
		if err := validateModes([]byte(body)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
