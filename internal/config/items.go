package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Item is a setting as the settings page shows it.
type Item struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Kind    string   `json:"kind"` // bool, int or choice
	Value   any      `json:"value"`
	Min     int      `json:"min,omitempty"`
	Max     int      `json:"max,omitempty"`
	Step    int      `json:"step,omitempty"`
	Unit    string   `json:"unit,omitempty"` // of an int: % or s
	Choices []string `json:"choices,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// Items are the settings the page shows, in its order, with their values in c.
func Items(c Config) []Item {
	items := []Item{
		{Key: "sidecar.auto_show", Label: "Auto-show sidecar", Kind: "bool", Value: c.Sidecar.AutoShow},
		{
			Key: "sidecar.width", Label: "Width", Kind: "int", Value: int(c.Sidecar.Width),
			Min: MinWidth, Max: MaxWidth, Step: 5, Unit: "%", Note: "applies to new sidecars",
		},
	}
	for _, tab := range []struct{ name, label string }{
		{"changes", "Changes tab"}, {"tasks", "Tasks tab"}, {"reminders", "Reminders tab"},
		{"prompts", "Prompts tab"},
	} {
		items = append(items, Item{
			Key: TabPrefix + tab.name, Label: tab.label, Kind: "bool", Value: slices.Contains(c.Plugins, tab.name),
		})
	}
	return append(items,
		Item{
			Key: "prompts.storage", Label: "Prompts kept in", Kind: "choice", Value: string(c.Prompts.Storage),
			Choices: []string{string(SQLite), string(Notes)},
		},
		Item{
			Key: "dashboard.open", Label: "Dashboard opens in", Kind: "choice", Value: string(c.Dashboard.Open),
			Choices: []string{string(Float), string(Tab)},
		},
		Item{Key: "pond.auto_show", Label: "Pond auto-show", Kind: "bool", Value: c.Pond.AutoShow},
		Item{Key: "resume.enabled", Label: "Resume after a Rex restart", Kind: "bool", Value: c.Resume.Enabled},
		Item{
			Key: "resume.mode", Label: "Resume programs", Kind: "choice", Value: string(c.Resume.Mode),
			Choices: slices.Clone(ResumeModes),
		},
		Item{
			Key: "autopilot.all", Label: "Autopilot for all agents", Kind: "bool", Value: c.Autopilot.All,
			Note: "takes what Claude recommends, also a merge, push or delete",
		},
		Item{
			Key: "autopilot.seconds", Label: "Autopilot answers after", Kind: "int", Value: int(c.Autopilot.Seconds),
			Min: MinSeconds, Max: MaxSeconds, Step: 5, Unit: "s",
		},
	)
}

// TabPrefix starts the keys of the tab toggles, which turn a name in the
// plugins list on or off.
const TabPrefix = "plugins."

// Get finds the item of key, with its value in c.
func Get(c Config, key string) (Item, bool) {
	for _, item := range Items(c) {
		if item.Key == key {
			return item, true
		}
	}
	return Item{}, false
}

// Parse reads text as a value of key's item: a bool, an int or one of its
// choices.
func Parse(key, text string) (any, error) {
	item, ok := Get(Defaults(), key)
	if !ok {
		return nil, fmt.Errorf("unknown setting %q", key)
	}
	switch item.Kind {
	case "bool":
		switch text {
		case "true", "on":
			return true, nil
		case "false", "off":
			return false, nil
		}
		return nil, fmt.Errorf("%s must be true, false, on or off, not %q", key, text)
	case "choice":
		if !slices.Contains(item.Choices, text) {
			return nil, fmt.Errorf("%s must be %s, not %q", key, strings.Join(item.Choices, ", "), text)
		}
		return text, nil
	default:
		n, err := strconv.Atoi(text)
		if err != nil || n < item.Min || n > item.Max {
			return nil, fmt.Errorf("%s must be a whole number from %d to %d, not %q", key, item.Min, item.Max, text)
		}
		return n, nil
	}
}
