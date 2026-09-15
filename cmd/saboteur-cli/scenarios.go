package main

import (
	"fmt"

	"github.com/vadimsemenykv/saboteur/client"
)

func runScenarios(e *env, cmd string, args []string) error {
	switch cmd {
	case "list":
		if _, err := parseCommand(e, newFlagSet("scenarios list"), args, 0, ""); err != nil {
			return err
		}
		list, err := e.client().ListScenarios(e.ctx)
		if err != nil {
			return err
		}
		if e.json() {
			if list == nil {
				list = []client.Scenario{}
			}
			return printJSON(e.stdout, list)
		}
		return printScenarios(e.stdout, list)

	case "activate":
		fs := newFlagSet("scenarios activate")
		var exclusive bool
		fs.BoolVar(&exclusive, "exclusive", false, "also disable every rule outside the scenario")
		pos, err := parseCommand(e, fs, args, 1, "a scenario id")
		if err != nil {
			return err
		}
		sc, err := e.client().ActivateScenario(e.ctx, pos[0], exclusive)
		if err != nil {
			return err
		}
		if e.json() {
			return printJSON(e.stdout, sc)
		}
		mode := ""
		if exclusive {
			mode = " (exclusive)"
		}
		fmt.Fprintf(e.stdout, "scenario %s activated%s, active=%s\n", sc.ID, mode, yesNo(sc.Active))
		return nil

	case "deactivate":
		pos, err := parseCommand(e, newFlagSet("scenarios deactivate"), args, 1, "a scenario id")
		if err != nil {
			return err
		}
		sc, err := e.client().DeactivateScenario(e.ctx, pos[0])
		if err != nil {
			return err
		}
		if e.json() {
			return printJSON(e.stdout, sc)
		}
		fmt.Fprintf(e.stdout, "scenario %s deactivated\n", sc.ID)
		return nil

	default:
		return usagef("unknown scenarios command %q", cmd)
	}
}
