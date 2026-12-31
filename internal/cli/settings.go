package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const settingsNotify = 300 * time.Millisecond

// runSettings speaks JSON, which the sidecar's settings page reads.
func runSettings(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	usage := func() int {
		printf(stderr, "Usage: raptorpack settings list\n       raptorpack settings get KEY\n       raptorpack settings set KEY VALUE\n")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	p, err := paths.New()
	if err != nil {
		printf(stderr, "raptorpack settings: %s\n", ui.Clean(err.Error()))
		return 1
	}
	var out any
	switch verb := args[0]; {
	case verb == "list" && len(args) == 1:
		var c config.Config
		if c, err = config.Load(p.Settings()); err == nil {
			out = config.Items(c)
		}
	case verb == "get" && len(args) == 2:
		var c config.Config
		if c, err = config.Load(p.Settings()); err == nil {
			item, ok := config.Get(c, args[1])
			if !ok {
				printf(stderr, "raptorpack settings: unknown setting %q\n", args[1])
				return 2
			}
			out = map[string]any{"key": item.Key, "value": item.Value}
		}
	case verb == "set" && len(args) == 3:
		value, parseErr := config.Parse(args[1], args[2])
		if parseErr != nil {
			printf(stderr, "raptorpack settings: %s\n", parseErr)
			return 2
		}
		if err = mayChange(args[1]); err != nil {
			break
		}
		if out, err = setSetting(p, args[1], value); err == nil {
			notifySettings(p)
		}
	default:
		return usage()
	}
	if err != nil {
		printf(stderr, "raptorpack settings: %s\n", ui.Clean(err.Error()))
		return 1
	}
	text, err := json.Marshal(out)
	if err != nil {
		printf(stderr, "raptorpack settings: %s\n", err)
		return 1
	}
	printf(stdout, "%s\n", text)
	return 0
}

// mayChange keeps an agent from switching Autopilot on, which answers in the user's place.
func mayChange(key string) error {
	if !strings.HasPrefix(key, "autopilot.") {
		return nil
	}
	_, err := questionCall(talkLimit, wire.MethodAutopilotAllowed, nil)
	if _, answered := errors.AsType[*wire.Error](err); err != nil && !answered {
		return fmt.Errorf("only the daemon can tell whether you or an agent runs this, so nothing was changed: %w", err)
	}
	return err
}

func setSetting(p paths.Paths, key string, value any) (config.Item, error) {
	var err error
	tab, isTab := strings.CutPrefix(key, config.TabPrefix)
	switch v := value.(type) {
	case bool:
		if isTab {
			_, err = config.SetPlugin(p.Settings(), tab, v)
			break
		}
		err = config.Set(p.Settings(), key, v)
	case int:
		err = config.Set(p.Settings(), key, v)
	case string:
		err = config.Set(p.Settings(), key, v)
	default:
		err = fmt.Errorf("%s can't be set to %v", key, value)
	}
	if err != nil {
		return config.Item{}, err
	}
	c, err := config.Load(p.Settings())
	item, _ := config.Get(c, key)
	return item, err
}

// notifySettings only makes a running daemon see the change sooner: it reads
// the file again within 2 seconds anyway, so every failure is ignored.
func notifySettings(p paths.Paths) {
	ctx, cancel := context.WithTimeout(context.Background(), settingsNotify)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: "settings"})
	if err != nil {
		return
	}
	defer c.Close()
	_ = c.Call(ctx, wire.MethodSettingsChanged, nil, nil)
}
