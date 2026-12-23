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
		{Key: "sidecar.width", Label: "Width", Kind: "int", Value: 30, Min: 10, Max: 90, Step: 5, Note: "applies to new sidecars"},
		{Key: "plugins.changes", Label: "Changes tab", Kind: "bool", Value: false},
		{Key: "plugins.tasks", Label: "Tasks tab", Kind: "bool", Value: false},
		{Key: "plugins.reminders", Label: "Reminders tab", Kind: "bool", Value: false},
	}
	if got := Items(Defaults()); !reflect.DeepEqual(got, want) {
		t.Errorf("Items(Defaults()) = %+v, want %+v", got, want)
	}
}

func TestItemsTabToggles(t *testing.T) {
	c := Defaults()
	c.Plugins = []string{"tasks"}
	var got []string
	for _, item := range Items(c)[2:] {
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
		`{"key":"sidecar.width","label":"Width","kind":"int","value":30,"min":10,"max":90,"step":5,"note":"applies to new sidecars"}`,
		`{"key":"plugins.changes","label":"Changes tab","kind":"bool","value":false}`,
	} {
		data, err := json.Marshal(items[i])
		if err != nil || string(data) != want {
			t.Errorf("json of %s = %s, %v, want %s", items[i].Key, data, err, want)
		}
	}
}
