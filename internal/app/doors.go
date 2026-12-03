package app

import (
	"sort"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Doors: which declared operations each door into GTT may reach. A door is something other than the human at the
// terminal: the Sonar server and `gtt mcp`. This file holds no list: each Bootstrap's catalog says, operation by
// operation, which doors offer it (`doors`), who may call it and what it does. What is here are the rules that no
// catalog may loosen.
//
// The terminal CLI is not a door: there the human types the command, which is the confirmation.

// Door names, as the catalog writes them.
const (
	DoorSonar = "sonar" // the local server of `gtt sonar`: the page of the human
	DoorMCP   = "mcp"   // `gtt mcp`: the agent
)

// declaresDoors: this Bootstrap's catalog says who may call what. An older one says nothing, and gets the doors
// it was released with (doors_legacy.go).
func declaresDoors(ops map[string]ports.Operation) bool {
	for _, o := range ops {
		if o.Who != "" {
			return true
		}
	}
	return false
}

// DoorAllows reports whether a door may reach an operation of this catalog.
//
// Only the page of the person ratifies, bound to the dry run they were shown. The agent's door never reaches an operation of the person, whatever the catalog says.
func DoorAllows(ops map[string]ports.Operation, door, op string) bool {
	o, declared := ops[op]
	if !declared {
		return false
	}
	if RatificationVerb(op) || o.Effect == "ratify" {
		// Only the person's page ratifies, and only what is bound to the dry run they were shown (/api/ratify): the operation says so by taking dry_sha.
		return door == DoorSonar && o.Effect == "ratify" && o.Who == "human" && o.HasArg("dry_sha") && containsDoor(o.Doors, DoorSonar)
	}
	if door == DoorMCP && (o.HumanAuthority || o.Who == "human") {
		return false
	}
	var listed []string
	if declaresDoors(ops) {
		listed = o.Doors
	} else {
		listed = legacyDoors(door, op)
	}
	for _, d := range listed {
		if d == door {
			return true
		}
	}
	return false
}

func containsDoor(list []string, door string) bool {
	for _, d := range list {
		if d == door {
			return true
		}
	}
	return false
}

// DoorOperations lists what a door may reach in this catalog.
func DoorOperations(ops map[string]ports.Operation, door string) []string {
	var out []string
	for name := range ops {
		if DoorAllows(ops, door, name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// RatificationVerb reports whether an operation is the ratification of something: approving, promoting,
// running, undoing, freezing, adopting an ADR. No door may reach one; the page shows the command to copy.
func RatificationVerb(op string) bool {
	switch op {
	case "approve", "promote", "undo", "freeze", "run.execute", "adr.adopt", "unfreeze", "inbox.promote",
		"epic.approve", "promotion.apply", "promotion.undo":
		return true
	}
	return false
}
