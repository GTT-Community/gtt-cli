package app

import (
	"reflect"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

func declared(who, effect string, human bool, doors ...string) ports.Operation {
	return ports.Operation{Who: who, Effect: effect, HumanAuthority: human, Mutates: effect != "read", Doors: doors}
}

// The doors come from the catalog: what it offers through a door is what the door reaches, and nothing else.
func TestDoorsAreWhatTheCatalogSays(t *testing.T) {
	ops := map[string]ports.Operation{
		"inbox.add":     declared("human", "write", true, DoorSonar),
		"inbox.park":    declared("human", "write", true),
		"agent.queue":   declared("any", "read", false, DoorMCP),
		"story.define":  declared("agent", "write", false, DoorMCP),
		"findings.list": declared("any", "read", false, DoorMCP),
	}
	if got := DoorOperations(ops, DoorSonar); !reflect.DeepEqual(got, []string{"inbox.add"}) {
		t.Errorf("the page reaches %v", got)
	}
	if got := DoorOperations(ops, DoorMCP); !reflect.DeepEqual(got, []string{"agent.queue", "findings.list", "story.define"}) {
		t.Errorf("the agent reaches %v", got)
	}
	if DoorAllows(ops, DoorSonar, "no.such") || DoorAllows(ops, "unknown", "inbox.add") {
		t.Error("what is not declared, or an unknown door, reaches nothing")
	}
	// in a catalog that declares doors, the compatibility list of older ones counts for nothing
	if DoorAllows(ops, DoorSonar, "inbox.park") {
		t.Error("inbox.park is offered by no door here")
	}
}

// No catalog loosens these: no door ratifies, and the agent's door never reaches an operation of the person.
func TestNoCatalogOpensWhatNoDoorMayReach(t *testing.T) {
	ops := map[string]ports.Operation{}
	for _, verb := range []string{"freeze", "epic.approve", "promotion.apply", "promotion.undo", "run.execute", "adr.adopt"} {
		ops[verb] = declared("any", "write", false, DoorSonar, DoorMCP)
	}
	ops["something.new"] = declared("any", "ratify", false, DoorSonar, DoorMCP)
	ops["inbox.add"] = declared("agent", "write", true, DoorMCP)
	ops["notes.add"] = declared("human", "write", false, DoorMCP)
	for name := range ops {
		if DoorAllows(ops, DoorMCP, name) {
			t.Errorf("the agent reaches %s", name)
		}
		if name != "inbox.add" && name != "notes.add" && DoorAllows(ops, DoorSonar, name) {
			t.Errorf("the page reaches %s, which ratifies", name)
		}
	}
}

// A Bootstrap older than the declared doors is served with what was offered then.
func TestAnOlderCatalogKeepsTheDoorsItWasReleasedWith(t *testing.T) {
	ops := map[string]ports.Operation{
		"backlog.set": {HumanAuthority: true, Mutates: true}, "inbox.add": {HumanAuthority: true, Mutates: true},
		"inbox.park": {HumanAuthority: true, Mutates: true}, "sonar.snapshot": {}, "promotion.apply": {HumanAuthority: true, Mutates: true},
	}
	if got := DoorOperations(ops, DoorSonar); !reflect.DeepEqual(got, []string{"backlog.set", "inbox.add"}) {
		t.Errorf("the page reaches %v", got)
	}
	if got := DoorOperations(ops, DoorMCP); !reflect.DeepEqual(got, []string{"sonar.snapshot"}) {
		t.Errorf("the agent reaches %v", got)
	}
}
