package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestItemsOfDefaults(t *testing.T) {
	want := []Item{
		{Key: "sidecar.auto_show", Label: "Auto-show sidecar", Kind: "bool", Value: true},
		{Key: "sidecar.width", Label: "Width", Kind: "int", Value: 30, Min: 10, Max: 90, Step: 5, Unit: "%", Note: "applies to new sidecars"},
		{Key: "plugins.changes", Label: "Changes tab", Kind: "bool", Value: false},
		{Key: "plugins.tasks", Label: "Tasks tab", Kind: "bool", Value: false},
		{Key: "plugins.reminders", Label: "Reminders tab", Kind: "bool", Value: false},
		{Key: "plugins.prompts", Label: "Prompts tab", Kind: "bool", Value: false},
		{Key: "prompts.storage", Label: "Prompts kept in", Kind: "choice", Value: "sqlite", Choices: []string{"sqlite", "notes"}},
		{Key: "dashboard.open", Label: "Dashboard opens in", Kind: "choice", Value: "float", Choices: []string{"float", "tab"}},
		{Key: "pond.auto_show", Label: "Pond auto-show", Kind: "bool", Value: true},
		{Key: "resume.enabled", Label: "Resume after a Rex restart", Kind: "bool", Value: true},
		{
			Key: "resume.mode", Label: "Resume programs", Kind: "choice", Value: "allow_full",
			Choices: []string{"allow_full", "allow_name", "any_full"},
		},
		{
			Key: "autopilot.all", Label: "Autopilot for all agents", Kind: "bool", Value: false,
			Note: "takes what Claude recommends, also a merge, push or delete",
		},
		{Key: "autopilot.seconds", Label: "Autopilot answers after", Kind: "int", Value: 10, Min: 3, Max: 600, Step: 5, Unit: "s"},
	}
	if got := Items(Defaults()); !reflect.DeepEqual(got, want) {
		t.Errorf("Items(Defaults()) = %+v, want %+v", got, want)
	}
}

func TestItemsTabToggles(t *testing.T) {
	c := Defaults()
	c.Plugins = []string{"tasks"}
	var got []string
	for _, item := range Items(c)[2:5] {
		got = append(got, fmt.Sprintf("%s=%v", item.Key, item.Value))
	}
	if want := "plugins.changes=false plugins.tasks=true plugins.reminders=false"; strings.Join(got, " ") != want {
		t.Errorf("toggles with plugins = [\"tasks\"]: %s, want %s", strings.Join(got, " "), want)
	}
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		key, text string
		want      any
		err       string
	}{
		{key: "sidecar.auto_show", text: "true", want: true},
		{key: "sidecar.auto_show", text: "on", want: true},
		{key: "sidecar.auto_show", text: "false", want: false},
		{key: "sidecar.auto_show", text: "off", want: false},
		{key: "sidecar.auto_show", text: "yes", err: "sidecar.auto_show must be true, false, on or off"},
		{key: "plugins.changes", text: "on", want: true},
		{key: "plugins.reminders", text: "off", want: false},
		{key: "plugins.tasks", text: "1", err: "plugins.tasks must be true, false, on or off"},
		{key: "plugins.other", text: "on", err: `unknown setting "plugins.other"`},
		{key: "sidecar.width", text: "10", want: 10},
		{key: "sidecar.width", text: "90", want: 90},
		{key: "sidecar.width", text: "9", err: "sidecar.width must be a whole number from 10 to 90"},
		{key: "sidecar.width", text: "91", err: "sidecar.width must be a whole number from 10 to 90"},
		{key: "sidecar.width", text: "wide", err: "sidecar.width must be a whole number from 10 to 90"},
		{key: "sidecar.width", text: "30.5", err: "sidecar.width must be a whole number from 10 to 90"},
		{key: "sidecar.side", text: "left", err: `unknown setting "sidecar.side"`},
		{key: "dashboard.open", text: "tab", want: "tab"},
		{key: "dashboard.open", text: "float", want: "float"},
		{key: "dashboard.open", text: "side", err: `dashboard.open must be float, tab, not "side"`},
		{key: "resume.mode", text: "any_full", want: "any_full"},
		{key: "resume.mode", text: "bogus", err: "resume.mode must be allow_full, allow_name, any_full"},
		{key: "resume.enabled", text: "off", want: false},
		{key: "pond.auto_show", text: "on", want: true},
		{key: "prompts.storage", text: "notes", want: "notes"},
		{key: "prompts.storage", text: "icloud", err: "prompts.storage must be sqlite, notes"},
		{key: "autopilot.all", text: "on", want: true},
		{key: "autopilot.all", text: "off", want: false},
		{key: "autopilot.all", text: "maybe", err: "autopilot.all must be true, false, on or off"},
		{key: "autopilot.seconds", text: "3", want: 3},
		{key: "autopilot.seconds", text: "600", want: 600},
		{key: "autopilot.seconds", text: "2", err: "autopilot.seconds must be a whole number from 3 to 600"},
		{key: "autopilot.seconds", text: "601", err: "autopilot.seconds must be a whole number from 3 to 600"},
	} {
		got, err := Parse(tc.key, tc.text)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("Parse(%q, %q) error = %v, want %q", tc.key, tc.text, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("Parse(%q, %q) = %#v, %v, want %#v", tc.key, tc.text, got, err, tc.want)
		}
	}
}

func TestGet(t *testing.T) {
	c := Defaults()
	c.Sidecar.Width = 45
	item, ok := Get(c, "sidecar.width")
	if !ok || item.Value != 45 || item.Label != "Width" {
		t.Errorf("Get(sidecar.width) = %+v, %v", item, ok)
	}
	if item, ok := Get(c, "sidecar.side"); ok {
		t.Errorf("Get(sidecar.side) = %+v, true", item)
	}
}

func TestItemJSON(t *testing.T) {
	items := Items(Defaults())
	for i, want := range []string{
		`{"key":"sidecar.auto_show","label":"Auto-show sidecar","kind":"bool","value":true}`,
		`{"key":"sidecar.width","label":"Width","kind":"int","value":30,"min":10,"max":90,"step":5,"unit":"%","note":"applies to new sidecars"}`,
		`{"key":"plugins.changes","label":"Changes tab","kind":"bool","value":false}`,
	} {
		data, err := json.Marshal(items[i])
		if err != nil || string(data) != want {
			t.Errorf("json of %s = %s, %v, want %s", items[i].Key, data, err, want)
		}
	}
	for i, want := range map[int]string{
		7:  `{"key":"dashboard.open","label":"Dashboard opens in","kind":"choice","value":"float","choices":["float","tab"]}`,
		12: `{"key":"autopilot.seconds","label":"Autopilot answers after","kind":"int","value":10,"min":3,"max":600,"step":5,"unit":"s"}`,
	} {
		data, err := json.Marshal(items[i])
		if err != nil || string(data) != want {
			t.Errorf("json of %s = %s, %v, want %s", items[i].Key, data, err, want)
		}
	}
}

func TestItemsOfAConfigWithoutResume(t *testing.T) {
	c, _, err := parse("[sidecar]\nwidth = 40\n[dashboard]\nopen = \"tab\"\n[pond]\nauto_show = false\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Resume != (Resume{Enabled: true, Mode: "allow_full"}) {
		t.Errorf("resume = %+v, want the defaults", c.Resume)
	}
	var got []string
	for _, item := range Items(c)[7:11] {
		got = append(got, fmt.Sprintf("%s=%v", item.Key, item.Value))
	}
	if want := "dashboard.open=tab pond.auto_show=false resume.enabled=true resume.mode=allow_full"; strings.Join(got, " ") != want {
		t.Errorf("items: %s, want %s", strings.Join(got, " "), want)
	}
}

func TestResumeModeRefused(t *testing.T) {
	if _, _, err := parse("[resume]\nmode = \"all\"\n"); err == nil || !strings.Contains(err.Error(), "allow_full, allow_name, any_full") {
		t.Errorf("mode all: %v", err)
	}
	c, _, err := parse("[resume]\nenabled = false\nmode = \"any_full\"\n")
	if err != nil || c.Resume != (Resume{Mode: "any_full"}) {
		t.Errorf("resume = %+v, %v", c.Resume, err)
	}
}
