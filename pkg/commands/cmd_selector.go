package commands

import (
	"context"
	"fmt"
	"strings"
)

// selectorCommand — управление context-selector из чата (/selector [on|off|check]).
// Без аргументов — статус. Правит agents.defaults.selector.enabled в конфиге
// (через Runtime-колбэк), без ручной правки config.json.
func selectorCommand() Definition {
	return Definition{
		Name:        "selector",
		Description: "Context-selector: status, on/off, check models",
		Handler: func(_ context.Context, req Request, rt *Runtime) error {
			if rt == nil || rt.SelectorGet == nil {
				return req.Reply(unavailableMsg)
			}
			arg := strings.ToLower(strings.TrimSpace(nthToken(req.Text, 1)))
			enabled, models := rt.SelectorGet()
			switch arg {
			case "":
				status := "off"
				if enabled {
					status = "on"
				}
				return req.Reply(fmt.Sprintf("Selector: %s\nModels: %s", status, strings.Join(models, ", ")))
			case "on", "off":
				want := arg == "on"
				if enabled == want {
					return req.Reply(fmt.Sprintf("Selector already %s", arg))
				}
				if rt.SelectorSet == nil {
					return req.Reply(unavailableMsg)
				}
				if err := rt.SelectorSet(want); err != nil {
					return req.Reply(fmt.Sprintf("Failed: %v", err))
				}
				return req.Reply(fmt.Sprintf("Selector %s (saved to config)", arg))
			case "check":
				if rt.SelectorCheck == nil {
					return req.Reply(unavailableMsg)
				}
				res, err := rt.SelectorCheck()
				if err != nil {
					return req.Reply(fmt.Sprintf("Check failed: %v", err))
				}
				return req.Reply(res)
			default:
				return req.Reply("Usage: /selector [on|off|check]")
			}
		},
	}
}
